package httpapi

import (
	"net/http"
)

// handleDisks lists the physical disks with their SMART verdict. It is an
// operator page: the disks are the thing recordings live on, and a disk that
// is about to fail is the one alert worth acting on before it happens.
func (s *Server) handleDisks(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		writeErr(w, apiError{Status: http.StatusServiceUnavailable, Code: "runtime_unavailable", Msg: "运行时未启动"})
		return
	}
	disks := s.d.Live.Disks(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"disks":    disks,
		"smartctl": s.d.Live.SmartctlAvailable(),
	})
}
