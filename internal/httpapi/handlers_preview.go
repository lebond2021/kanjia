package httpapi

import (
	"errors"
	"net/http"

	"kanjia/internal/runtime"
	"kanjia/internal/store"
)

// handlePreview returns the newest decoded frame of a lens as a JPEG. It is the
// cheap "is anything actually arriving" check for the dashboard.
//
// Three answers, three meanings (KJ-R13-001):
//
//	200 — here is a frame
//	503 + Retry-After — the lens exists but has no frame yet (retry shortly)
//	404 — there is no such lens
//
// Collapsing the middle case into 404 made a normal restart look like a broken
// camera in the settings preview and in the browser console. 425 Too Early was
// the first attempt and was wrong: RFC 8470 defines it for replaying TLS early
// data, not for "not ready yet", and caches and clients treat it accordingly
// (KJ-R16-004). 503 with a machine-readable code is the honest answer.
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
		switch {
		case errors.Is(err, runtime.ErrPreviewNotReady):
			w.Header().Set("Retry-After", "1")
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error":   "preview_not_ready",
				"message": "这一路还没有解出画面，稍后再试",
			})
		case errors.Is(err, store.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error":   "preview_unavailable",
				"message": "这一路没有画面预览",
			})
		default:
			writeErr(w, err)
		}
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf)
}
