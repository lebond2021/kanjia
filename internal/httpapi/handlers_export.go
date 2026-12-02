package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"kanjia/internal/runtime"
)

// handleExportPlan answers what a download would contain before the browser
// starts it, so the UI can show the size and the holes in the window.
func (s *Server) handleExportPlan(w http.ResponseWriter, r *http.Request) {
	lens := r.URL.Query().Get("lens")
	from := parseInt64Or(r.URL.Query().Get("from"), 0)
	to := parseInt64Or(r.URL.Query().Get("to"), 0)
	if lens == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_request", "message": "需要指定镜头"})
		return
	}
	if to == 0 {
		to = time.Now().UnixMilli()
	}
	plan, err := s.d.Live.PlanExport(r.Context(), lens, from, to)
	if err != nil {
		writeExportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

// handleExport streams one concatenated MP4 for the window. Segments are copied,
// not re-encoded, so the download starts in a second or two even for hours.
func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	lens := r.URL.Query().Get("lens")
	from := parseInt64Or(r.URL.Query().Get("from"), 0)
	to := parseInt64Or(r.URL.Query().Get("to"), 0)
	if lens == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_request", "message": "需要指定镜头"})
		return
	}
	if to == 0 {
		to = time.Now().UnixMilli()
	}
	plan, err := s.d.Live.PlanExport(r.Context(), lens, from, to)
	if err != nil {
		writeExportError(w, err)
		return
	}
	name := fmt.Sprintf("kanjia-%s-%s-%s.mp4",
		safeName(lens),
		time.UnixMilli(plan.FromMS).Format("20060102-1504"),
		time.UnixMilli(plan.ToMS).Format("1504"))
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("X-Kanjia-Segments", fmt.Sprint(plan.Segments))
	w.Header().Set("Cache-Control", "no-store")
	if _, err := s.d.Live.ExportMP4(r.Context(), lens, plan.FromMS, plan.ToMS, w); err != nil {
		// Headers are already out; the client sees a truncated file rather than a
		// status code, so at least leave a trail in the log.
		s.d.Log.Warn("export failed", "lens", lens, "err", err)
	}
}

func writeExportError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, runtime.ErrExportEmpty):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "export_empty", "message": err.Error()})
	case errors.Is(err, context.Canceled):
		writeJSON(w, http.StatusRequestTimeout, map[string]any{"error": "canceled", "message": "请求已取消"})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "export_failed", "message": err.Error()})
	}
}

func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}
