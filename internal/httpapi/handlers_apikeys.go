package httpapi

import (
	"net/http"
	"strings"
	"time"

	"kanjia/internal/store"
)

type apiKeyPayload struct {
	Name   string   `json:"name"`
	Scopes []string `json:"scopes"`
}

func normalizeScopes(in []string) ([]string, string) {
	if len(in) == 0 {
		return []string{ScopeRead}, ""
	}
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.ToLower(strings.TrimSpace(s))
		switch s {
		case ScopeRead, ScopeWrite:
		default:
			return nil, "scope 只能是 read 或 write"
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, ""
}

func (s *Server) handleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := s.d.Store.ListAPIKeys(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	if keys == nil {
		keys = []store.APIKey{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func (s *Server) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	var p apiKeyPayload
	if err := decodeJSON(w, r, &p); err != nil {
		writeErr(w, err)
		return
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || len(p.Name) > 60 {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "名字要有 1–60 个字", Code: "invalid_name"})
		return
	}
	scopes, msg := normalizeScopes(p.Scopes)
	if msg != "" {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: msg, Code: "invalid_scope"})
		return
	}
	token, prefix, hash, err := newAPIKeyToken()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "生成密钥失败", Code: "internal"})
		return
	}
	key := store.APIKey{
		ID:        newID(),
		Name:      p.Name,
		Prefix:    prefix,
		Scopes:    scopes,
		CreatedAt: time.Now().UnixMilli(),
	}
	if err := s.d.Store.CreateAPIKey(r.Context(), key, hash); err != nil {
		writeErr(w, err)
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "apikey.create", p.Name+" "+strings.Join(scopes, ","), clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	// The plaintext token is returned exactly once: only its hash is stored.
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "key": key, "token": token})
}

func (s *Server) handleDeleteAPIKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeErr(w, errBadRequest("missing id"))
		return
	}
	if err := s.d.Store.DeleteAPIKey(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "apikey.delete", id, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
