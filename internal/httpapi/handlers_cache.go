package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// handleCacheUsage reports the transcode/HLS scratch footprint and its cap.
func (s *Server) handleCacheUsage(w http.ResponseWriter, r *http.Request) {
	usage, err := s.d.Live.CacheUsage()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error":   "cache_unavailable",
			"message": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, usage)
}

// handlePurgeCache deletes the oldest scratch files. A body without an explicit
// "dry_run": false only previews, because a preview is what the settings page
// shows before the operator confirms.
func (s *Server) handlePurgeCache(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DryRun *bool `json:"dry_run"`
	}
	dryRun := true
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&body); err == nil && body.DryRun != nil {
		dryRun = *body.DryRun
	}
	res, err := s.d.Live.PurgeCache(r.Context(), dryRun)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error":   "cache_purge_failed",
			"message": err.Error(),
		})
		return
	}
	usage, _ := s.d.Live.CacheUsage()
	_ = s.d.Store.Audit(r.Context(), "admin", "cache.purge",
		fmt.Sprintf("dry_run=%v removed=%d bytes=%d", dryRun, res.Removed, res.RemovedBytes),
		clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res, "usage": usage})
}
