package httpapi

import "net/http"

// handleCalibrateFaces reports where the stored candidates score against the
// current library, so the threshold can be tuned with numbers.
func (s *Server) handleCalibrateFaces(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "no_runtime", "message": "这个实例没有启动识别运行时"})
		return
	}
	out, err := s.d.Live.CalibrateFaces(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "calibrate_failed", "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "calibration": out})
}
