package httpapi

import (
	"net/http"
)

// handlePreview returns the newest decoded frame of a lens as a JPEG. It is the
// cheap "is anything actually arriving" check for the dashboard.
func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	lens := r.URL.Query().Get("lens")
	if lens == "" {
		writeErr(w, errBadRequest("lens is required"))
		return
	}
	if s.d.Live == nil {
		writeErr(w, errNotFound("live runtime is not available"))
		return
	}
	buf, err := s.d.Live.PreviewJPEG(lens)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf)
}
