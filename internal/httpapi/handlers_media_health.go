package httpapi

import (
	"context"
	"net/http"
	"time"
)

// handleMediaHealth answers "is this camera actually delivering video?" with the
// timestamps behind the answer: last frame, last keyframe, first-frame latency,
// reconnects, and the recording state of every lens. Read-only, available to any
// authenticated user, because a black picture is not an administrative secret.
func (s *Server) handleMediaHealth(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "runtime_unavailable"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "report": s.d.Live.MediaHealth(ctx)})
}
