package httpapi

import (
	"net/http"
	"strconv"

	"kanjia/internal/runtime"
)

// handleFaceClusters lists groups of unnamed crops that look like one person.
// It does not name anything: creating the person is a separate call, so an
// operator can look at the group before it becomes a person in the library.
func (s *Server) handleFaceClusters(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "runtime_unavailable", "message": "识别器没启动"})
		return
	}
	minSize := 3
	if v := r.URL.Query().Get("min_size"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 20 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_min_size", "message": "min_size 要在 1 到 20 之间"})
			return
		}
		minSize = n
	}
	threshold := 0.0
	if v := r.URL.Query().Get("threshold"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 0.3 || f > 0.9 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_threshold", "message": "threshold 要在 0.3 到 0.9 之间"})
			return
		}
		threshold = f
	}
	clusters, err := s.d.Live.ClusterUnknown(r.Context(), minSize, threshold)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "cluster_failed", "message": err.Error()})
		return
	}
	if clusters == nil {
		clusters = []runtime.FaceCluster{}
	}
	used := 0
	for _, c := range clusters {
		used += c.Size
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"clusters":   clusters,
		"count":      len(clusters),
		"candidates": used,
		"min_size":   minSize,
	})
}
