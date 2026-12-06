package httpapi

import (
	"net/http"
	"strings"
	"time"

	"kanjia/internal/store"
)

// boardPayload is the admin-side shape for creating and editing a share board.
type boardPayload struct {
	Name        string   `json:"name"`
	Layout      string   `json:"layout"`       // grid | wall
	Lenses      []string `json:"lenses"`       // lens ids, in display order
	ShowEvents  *bool    `json:"show_events"`  // default true
	ExpireDays  int      `json:"expire_days"`  // 0 = never
	Enabled     *bool    `json:"enabled"`      // default true
}

const (
	boardLayoutGrid = "grid"
	boardLayoutWall     = "wall"
	boardLayoutCarousel = "carousel"
)

// validBoardLayout keeps the three viewer modes in one place: grid is the
// responsive wall, wall is a fixed 2x2, carousel shows one lens at a time.
func validBoardLayout(v string) bool {
	switch v {
	case boardLayoutGrid, boardLayoutWall, boardLayoutCarousel:
		return true
	}
	return false
}

func (s *Server) handleListBoards(w http.ResponseWriter, r *http.Request) {
	boards, err := s.d.Store.ListBoards(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	if boards == nil {
		boards = []store.Board{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"boards": boards})
}

func (s *Server) handleCreateBoard(w http.ResponseWriter, r *http.Request) {
	var p boardPayload
	if err := decodeJSON(w, r, &p); err != nil {
		writeErr(w, err)
		return
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || len(p.Name) > 60 {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "名字要有 1–60 个字", Code: "invalid_name"})
		return
	}
	layout := p.Layout
	if layout == "" {
		layout = boardLayoutGrid
	}
	if !validBoardLayout(layout) {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "布局只能是 grid、wall 或 carousel", Code: "invalid_layout"})
		return
	}
	lenses, msg := s.validateBoardLenses(r, p.Lenses)
	if msg != "" {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: msg, Code: "invalid_lens"})
		return
	}
	if p.ExpireDays < 0 || p.ExpireDays > 3650 {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "有效期 0–3650 天", Code: "invalid_expiry"})
		return
	}
	showEvents := true
	if p.ShowEvents != nil {
		showEvents = *p.ShowEvents
	}
	secret, err := newShareSecret()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "生成链接失败", Code: "internal"})
		return
	}
	b := store.Board{
		ID:         newID(),
		Name:       p.Name,
		Layout:     layout,
		Lenses:     lenses,
		ShowEvents: showEvents,
		Enabled:    true,
		CreatedAt:  time.Now().UnixMilli(),
	}
	if p.ExpireDays > 0 {
		b.ExpiresMs = time.Now().Add(time.Duration(p.ExpireDays) * 24 * time.Hour).UnixMilli()
	}
	if err := s.d.Store.CreateBoard(r.Context(), b, hashShareSecret(secret)); err != nil {
		writeErr(w, err)
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "board.create", b.Name, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "board": b, "token": secret, "url": shareURL(r, secret),
	})
}

func (s *Server) handleUpdateBoard(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cur, err := s.d.Store.GetBoard(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	var p boardPayload
	if err := decodeJSON(w, r, &p); err != nil {
		writeErr(w, err)
		return
	}
	if name := strings.TrimSpace(p.Name); name != "" {
		if len(name) > 60 {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: "名字最多 60 个字", Code: "invalid_name"})
			return
		}
		cur.Name = name
	}
	if p.Layout != "" {
		if !validBoardLayout(p.Layout) {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: "布局只能是 grid、wall 或 carousel", Code: "invalid_layout"})
			return
		}
		cur.Layout = p.Layout
	}
	if p.Lenses != nil {
		lenses, msg := s.validateBoardLenses(r, p.Lenses)
		if msg != "" {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: msg, Code: "invalid_lens"})
			return
		}
		cur.Lenses = lenses
	}
	if p.ShowEvents != nil {
		cur.ShowEvents = *p.ShowEvents
	}
	if p.Enabled != nil {
		cur.Enabled = *p.Enabled
	}
	// Expiry is only rewritten when the field is present; a negative value means
	// "never expire", which is how the UI's 永久 option is expressed.
	if p.ExpireDays != 0 {
		if p.ExpireDays < 0 || p.ExpireDays > 3650 {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: "有效期 0–3650 天", Code: "invalid_expiry"})
			return
		}
		cur.ExpiresMs = time.Now().Add(time.Duration(p.ExpireDays) * 24 * time.Hour).UnixMilli()
	}
	if err := s.d.Store.UpdateBoard(r.Context(), cur); err != nil {
		writeErr(w, err)
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "board.update", cur.Name, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "board": cur})
}

func (s *Server) handleDeleteBoard(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.d.Store.DeleteBoard(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "board.delete", id, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleRotateBoard replaces the share secret. The old link stops working the
// moment this returns, which is the point: it is the "someone screenshotted the
// link" button.
func (s *Server) handleRotateBoard(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.d.Store.GetBoard(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	secret, err := newShareSecret()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "生成链接失败", Code: "internal"})
		return
	}
	if err := s.d.Store.RotateBoardToken(r.Context(), id, hashShareSecret(secret)); err != nil {
		writeErr(w, err)
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "board.rotate", id, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "token": secret, "url": shareURL(r, secret)})
}

// validateBoardLenses keeps unknown ids out of the database and returns the
// list in the caller's order (the order is the wall layout).
func (s *Server) validateBoardLenses(r *http.Request, in []string) ([]string, string) {
	if len(in) == 0 {
		return nil, "至少选择一个镜头"
	}
	if len(in) > 16 {
		return nil, "最多 16 个镜头"
	}
	lenses, err := s.d.Store.ListLenses(r.Context(), "")
	if err != nil {
		return nil, "读取镜头失败"
	}
	known := make(map[string]bool, len(lenses))
	for _, l := range lenses {
		known[l.ID] = true
	}
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, id := range in {
		if !known[id] {
			return nil, "镜头不存在：" + id
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, ""
}

// shareURL builds the absolute link from the request. Behind a reverse proxy
// with trust_proxy the X-Forwarded-* headers carry the public scheme/host.
func shareURL(r *http.Request, secret string) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if v := r.Header.Get("X-Forwarded-Proto"); v != "" && strings.HasPrefix(r.URL.Path, "/api/") {
		scheme = strings.TrimSpace(v)
	}
	host := r.Host
	if v := r.Header.Get("X-Forwarded-Host"); v != "" {
		host = strings.TrimSpace(v)
	}
	return scheme + "://" + host + "/share/" + secret
}
