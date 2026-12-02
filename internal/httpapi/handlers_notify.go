package httpapi

import (
	"errors"
	"net/http"
)

// notifyTestPayload selects which channel to probe.
type notifyTestPayload struct {
	Target string `json:"target"`
}

// handleNotifyTest delivers a synthetic event so the operator can prove a
// webhook or MQTT bridge works without waiting for real motion.
func (s *Server) handleNotifyTest(w http.ResponseWriter, r *http.Request) {
	var p notifyTestPayload
	if err := decodeJSON(w, r, &p); err != nil {
		writeErr(w, err)
		return
	}
	var testErr error
	if s.d.Live != nil {
		testErr = s.d.Live.SendTestNotification(r.Context(), p.Target)
	} else {
		testErr = errors.New("runtime is not available")
	}
	if testErr != nil {
		_ = s.d.Store.Audit(r.Context(), "admin", "notify.test_failed", p.Target+": "+testErr.Error(), clientIP(r, s.d.Cfg.HTTP.TrustProxy))
		writeErr(w, errBadRequest(testErr.Error()))
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "notify.test", p.Target, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "target": p.Target})
}
