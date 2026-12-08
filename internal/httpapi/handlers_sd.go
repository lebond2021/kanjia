package httpapi

import (
	"net/http"
	"time"
)

// handleSDTimeline answers what the camera recorded on its own SD card.
//
// This is the one part of the library that only exists on the camera: the NAS
// keeps its own recordings, but the card keeps recording when the NAS is off or
// the network is down, so it is where you look when something is missing.
func (s *Server) handleSDTimeline(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		writeErr(w, apiError{Status: http.StatusServiceUnavailable, Code: "runtime_unavailable", Msg: "运行时未启动"})
		return
	}
	id := r.PathValue("id")
	if id == "" {
		writeErr(w, apiError{Status: http.StatusBadRequest, Code: "bad_camera", Msg: "缺少相机 ID"})
		return
	}

	day := time.Now()
	if v := r.URL.Query().Get("day"); v != "" {
		t, err := time.ParseInLocation("2006-01-02", v, time.Local)
		if err != nil {
			writeErr(w, apiError{Status: http.StatusBadRequest, Code: "bad_day", Msg: "day 要写成 2006-01-02"})
			return
		}
		day = t
	}

	segments, days, err := s.d.Live.SDIndex(r.Context(), id, day)
	if err != nil {
		writeErr(w, apiError{Status: http.StatusBadGateway, Code: "sd_unavailable", Msg: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"day":      day.Format("2006-01-02"),
		"segments": segments,
		"days":     days,
	})
}
