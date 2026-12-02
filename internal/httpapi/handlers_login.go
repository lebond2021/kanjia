package httpapi

import (
	"net/http"

	"kanjia/internal/xiaomi/login"
)

type loginSnapshot struct {
	State     login.State `json:"state"`
	Error     string      `json:"error,omitempty"`
	ExpiresAt int64       `json:"expires_at_ms"`
	HasQR     bool        `json:"has_qr"`
}

func (s *Server) loginView(snap login.Snapshot) loginSnapshot {
	return loginSnapshot{State: snap.State, Error: snap.Error, ExpiresAt: snap.ExpiresAt, HasQR: len(snap.QR) > 0}
}

// handleLoginStart opens a fresh Xiaomi login ticket (POST) so the UI can show a QR.
func (s *Server) handleLoginStart(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		writeErr(w, errBadRequest("runtime is not available"))
		return
	}
	snap, err := s.d.Live.StartLogin(r.Context())
	if err != nil {
		writeErr(w, errBadRequest(err.Error()))
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "xiaomi.login.start", "", clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, s.loginView(snap))
}

// handleLoginStatus advances the attempt; once Xiaomi confirms, tokens are stored.
func (s *Server) handleLoginStatus(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		writeErr(w, errBadRequest("runtime is not available"))
		return
	}
	snap, err := s.d.Live.LoginStatus(r.Context())
	if err != nil && err != login.ErrNotFound {
		writeJSON(w, http.StatusOK, s.loginView(snap))
		return
	}
	out := s.loginView(snap)
	writeJSON(w, http.StatusOK, out)
}

// handleLoginQR serves the current ticket as a PNG so <img> can render it.
func (s *Server) handleLoginQR(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		http.Error(w, "runtime is not available", http.StatusServiceUnavailable)
		return
	}
	png := s.d.Live.LoginQR()
	if len(png) == 0 {
		http.Error(w, "no active login", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(png)
}

// handleLoginCancel throws the ticket away.
func (s *Server) handleLoginCancel(w http.ResponseWriter, r *http.Request) {
	if s.d.Live != nil {
		s.d.Live.CancelLogin()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
