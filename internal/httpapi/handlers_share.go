package httpapi

import (
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"kanjia/internal/runtime"
	"kanjia/internal/store"
	"kanjia/internal/web"
)

// shareLens is the public shape of a lens on a board.
type shareLens struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Camera string `json:"camera"`
}

// shareEvent is the public shape of an event: no paths, no internal scores
// beyond what the badge needs.
type shareEvent struct {
	ID       int64   `json:"id"`
	Lens     string  `json:"lens"`
	Type     string  `json:"type"`
	Score    float64 `json:"score"`
	StartMS  int64   `json:"start_ms"`
	EndMS    int64   `json:"end_ms"`
	HasThumb bool    `json:"has_thumb"`
}

// shareBoard resolves the token in the path. A disabled or expired board is
// indistinguishable from a wrong token from the outside: both 404.
func (s *Server) shareBoard(w http.ResponseWriter, r *http.Request) (store.Board, bool) {
	token := r.PathValue("token")
	if token == "" {
		writeShareErr(w, http.StatusNotFound, "链接无效")
		return store.Board{}, false
	}
	b, err := s.d.Store.FindBoardByToken(r.Context(), hashShareSecret(token))
	if err != nil || !b.Enabled {
		writeShareErr(w, http.StatusNotFound, "链接无效或已被停用")
		return store.Board{}, false
	}
	if b.ExpiresMs > 0 && time.Now().UnixMilli() > b.ExpiresMs {
		writeShareErr(w, http.StatusNotFound, "链接已过期")
		return store.Board{}, false
	}
	_ = s.d.Store.TouchBoard(r.Context(), b.ID, time.Now().UnixMilli())
	return b, true
}

func writeShareErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func boardHasLens(b store.Board, lens string) bool {
	for _, id := range b.Lenses {
		if id == lens {
			return true
		}
	}
	return false
}

// handleSharePage serves the standalone viewer. The page reads the token from
// location.pathname and calls the JSON endpoints below.
func (s *Server) handleSharePage(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.shareBoard(w, r); !ok {
		return
	}
	body, err := web.SharePage()
	if err != nil {
		http.Error(w, "share page missing", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(body)
}

// handleShareConfig returns everything the viewer needs for its first paint.
func (s *Server) handleShareConfig(w http.ResponseWriter, r *http.Request) {
	b, ok := s.shareBoard(w, r)
	if !ok {
		return
	}
	cams, err := s.d.Store.ListCameras(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	camName := make(map[string]string, len(cams))
	for _, c := range cams {
		camName[c.ID] = c.Name
	}
	lenses, err := s.d.Store.ListLenses(r.Context(), "")
	if err != nil {
		writeErr(w, err)
		return
	}
	byID := make(map[string]store.Lens, len(lenses))
	for _, l := range lenses {
		byID[l.ID] = l
	}
	out := make([]shareLens, 0, len(b.Lenses))
	for _, id := range b.Lenses {
		name := id
		cam := ""
		if l, ok := byID[id]; ok {
			if l.Name != "" {
				name = l.Name
			}
			cam = camName[l.CameraID]
		}
		out = append(out, shareLens{ID: id, Name: name, Camera: cam})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":         b.Name,
		"layout":       b.Layout,
		"show_events":  b.ShowEvents,
		"lenses":       out,
		"now_ms":       time.Now().UnixMilli(),
		"live_height":  s.d.Cfg.Stream.LiveHeight,
		"has_password": false,
	})
}

// handleShareEvents merges the recent events of every lens on the board.
func (s *Server) handleShareEvents(w http.ResponseWriter, r *http.Request) {
	b, ok := s.shareBoard(w, r)
	if !ok {
		return
	}
	limit := 12
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 50 {
		limit = v
	}
	typ := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("type")))
	var all []store.Event
	for _, lens := range b.Lenses {
		evs, err := s.d.Store.ListEvents(r.Context(), store.EventFilter{
			LensID: lens, Type: typ, Limit: limit,
		})
		if err != nil {
			writeErr(w, err)
			return
		}
		all = append(all, evs...)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].StartMS > all[j].StartMS })
	if len(all) > limit {
		all = all[:limit]
	}
	out := make([]shareEvent, 0, len(all))
	for _, e := range all {
		out = append(out, shareEvent{
			ID: e.ID, Lens: e.LensID, Type: e.Type, Score: e.Score,
			StartMS: e.StartMS, EndMS: e.EndMS, HasThumb: e.ThumbPath != "",
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": out})
}

// handleShareThumb serves an event thumbnail, but only for lenses on the board.
func (s *Server) handleShareThumb(w http.ResponseWriter, r *http.Request) {
	b, ok := s.shareBoard(w, r)
	if !ok {
		return
	}
	id, err := pathInt64(r, "id")
	if err != nil {
		writeShareErr(w, http.StatusBadRequest, "bad event id")
		return
	}
	ev, err := s.d.Store.GetEvent(r.Context(), id)
	if err != nil || !boardHasLens(b, ev.LensID) || ev.ThumbPath == "" {
		writeShareErr(w, http.StatusNotFound, "没有这张图")
		return
	}
	f, err := os.Open(ev.ThumbPath)
	if err != nil {
		writeShareErr(w, http.StatusNotFound, "图片已删除")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeShareErr(w, http.StatusInternalServerError, "读取失败")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	http.ServeContent(w, r, "thumb.jpg", st.ModTime(), f)
}

// handleSharePreview returns a live JPEG frame for a board tile.
func (s *Server) handleSharePreview(w http.ResponseWriter, r *http.Request) {
	b, ok := s.shareBoard(w, r)
	if !ok {
		return
	}
	lens := r.URL.Query().Get("lens")
	if !boardHasLens(b, lens) {
		writeShareErr(w, http.StatusNotFound, "这个镜头不在看板上")
		return
	}
	if s.d.Live == nil {
		writeShareErr(w, http.StatusServiceUnavailable, "取流未就绪")
		return
	}
	buf, err := s.d.Live.PreviewJPEG(lens)
	if err != nil {
		writeShareErr(w, http.StatusServiceUnavailable, "还没有画面")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(buf)
}

// handleShareLive streams fMP4. Share viewers always get H.264 at the
// configured live height: the browser mix behind a public link is unknown, and
// HEVC with no GPU is a black rectangle.
func (s *Server) handleShareLive(w http.ResponseWriter, r *http.Request) {
	b, ok := s.shareBoard(w, r)
	if !ok {
		return
	}
	lens := strings.TrimSuffix(r.PathValue("lens"), ".mp4")
	if !boardHasLens(b, lens) {
		writeShareErr(w, http.StatusNotFound, "这个镜头不在看板上")
		return
	}
	if s.d.Live == nil {
		writeShareErr(w, http.StatusServiceUnavailable, "取流未就绪")
		return
	}
	opt := runtime.LiveOptions{Codec: "h264", Height: s.d.Cfg.Stream.LiveHeight}
	if h, err := strconv.Atoi(r.URL.Query().Get("height")); err == nil && h >= 240 && h <= 2160 {
		opt.Height = h
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	if err := s.d.Live.LiveMP4(r.Context(), lens, w, opt); err != nil && r.Context().Err() == nil {
		s.d.Log.Debug("share live ended", "lens", lens, "err", err)
	}
}

// handleShareHLS serves the HLS files for Safari and TVs that cannot do MSE.
func (s *Server) handleShareHLS(w http.ResponseWriter, r *http.Request) {
	b, ok := s.shareBoard(w, r)
	if !ok {
		return
	}
	lens := r.PathValue("lens")
	name := r.PathValue("file")
	if !boardHasLens(b, lens) || name == "" {
		writeShareErr(w, http.StatusNotFound, "文件不存在")
		return
	}
	if s.d.Live == nil {
		writeShareErr(w, http.StatusServiceUnavailable, "取流未就绪")
		return
	}
	path, err := s.d.Live.HLSFile(lens, name, runtime.HLSProfile{})
	if err != nil {
		writeShareErr(w, http.StatusNotFound, "文件不存在")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeShareErr(w, http.StatusNotFound, "文件不存在")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeShareErr(w, http.StatusInternalServerError, "读取失败")
		return
	}
	switch {
	case strings.HasSuffix(name, ".m3u8"):
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	case strings.HasSuffix(name, ".m4s"):
		w.Header().Set("Content-Type", "video/iso.segment")
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, st.ModTime(), f)
}
