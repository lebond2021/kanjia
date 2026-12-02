package httpapi

import (
	"errors"
	"net/http"

	"kanjia/internal/runtime"
	"kanjia/internal/xiaomi/miotspec"
)

// handlePTZCaps reports which cloud controls a lens supports. Cameras without a
// PTZ service in their MIoT spec come back supported=false with a reason, which
// the UI uses to hide the panel instead of offering dead buttons.
func (s *Server) handlePTZCaps(w http.ResponseWriter, r *http.Request) {
	lens := r.PathValue("lens")
	caps, err := s.d.Live.PTZCapabilities(r.Context(), lens)
	if err != nil {
		if errors.Is(err, miotspec.ErrAuth) {
			writeErr(w, apiError{Status: http.StatusBadRequest, Code: "xiaomi_auth", Msg: "小米账号凭据缺失或已失效，先在系统页重新登录"})
			return
		}
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, caps)
}

// handlePTZ applies one command (preset / calibrate / tracking).
func (s *Server) handlePTZ(w http.ResponseWriter, r *http.Request) {
	lens := r.PathValue("lens")
	var req runtime.PTZRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.d.Live.PTZ(r.Context(), lens, req); err != nil {
		if errors.Is(err, miotspec.ErrAuth) {
			writeErr(w, apiError{Status: http.StatusBadRequest, Code: "xiaomi_auth", Msg: "小米账号凭据缺失或已失效，先在系统页重新登录"})
			return
		}
		writeErr(w, apiError{Status: http.StatusBadGateway, Code: "ptz_failed", Msg: err.Error()})
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "ptz."+req.Op, lens, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
