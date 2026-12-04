package httpapi

import (
	"fmt"
	"net/http"
)

// handleScanNativeFaces backfills the picker from the recordings instead of the
// event thumbnails: a person 59 px tall in the decoded frame gives an 8 px face,
// while the 2560x1440 segment still has 40-110 px to work with. Slow by design
// (one ffmpeg seek per event), so the window and the event count are bounded and
// the caller gets the counts back.
func (s *Server) handleScanNativeFaces(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Hours int `json:"hours"`
		Limit int `json:"limit"`
	}
	if err := decodeJSON(w, r, &p); err != nil {
		return
	}
	if s.d.Live == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "runtime_unavailable"})
		return
	}
	ctx := r.Context()
	res, err := s.d.Live.ScanNativeFaces(ctx, p.Hours, p.Limit)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "scan_failed", "message": err.Error()})
		return
	}
	_ = s.d.Store.Audit(ctx, "admin", "faces.scan_native",
		fmt.Sprintf("hours=%d scanned=%d stored=%d", res.Hours, res.Scanned, res.Stored), "")
	msg := ""
	if res.Stored == 0 {
		msg = "这段时间里没有找到能登记的人脸；确认录像还在（归档/保留可能已经删掉）"
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res, "message": msg})
}
