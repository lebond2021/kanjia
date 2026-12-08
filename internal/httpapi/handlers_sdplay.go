package httpapi

import (
	"net/http"
	"strconv"
	"strings"
)

// handleSDPlay streams a stretch of the camera's SD card as fragmented MP4.
//
// from is a unix second taken from the timeline endpoint, speed is 1, 4 or 16.
// The camera can only serve this by giving up its live session, so the caller
// should expect the live tile to blink while a playback is open.
func (s *Server) handleSDPlay(w http.ResponseWriter, r *http.Request) {
	lens := strings.TrimSuffix(r.PathValue("lens"), ".mp4")
	if lens == "" || !strings.Contains(lens, "#") {
		writeErr(w, errBadRequest("lens must look like <camera>#<channel>"))
		return
	}
	if s.d.Live == nil {
		writeErr(w, errNotFound("no live runtime"))
		return
	}
	q := r.URL.Query()
	from, err := strconv.ParseInt(q.Get("from"), 10, 64)
	if err != nil || from <= 0 {
		writeErr(w, errBadRequest("from must be a unix second"))
		return
	}
	speed := 1
	if v := q.Get("speed"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			writeErr(w, errBadRequest("speed must be 1, 4 or 16"))
			return
		}
		speed = n
	}
	if speed != 1 && speed != 4 && speed != 16 {
		writeErr(w, errBadRequest("speed must be 1, 4 or 16"))
		return
	}
	// v=h264 asks for a re-encode: the card stores HEVC, and most browsers have
	// no HEVC decoder. Copying is cheaper, so it stays the default.
	transcode := q.Get("v") == "h264"

	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	onAudio := func(hasAudio bool) {
		if hasAudio {
			w.Header().Set("X-SD-Audio", "1")
		} else {
			w.Header().Set("X-SD-Audio", "0")
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	if err := s.d.Live.SDPlay(r.Context(), lens, from, speed, w, onAudio, transcode); err != nil && r.Context().Err() == nil {
		s.d.Log.Debug("sd stream ended", "lens", lens, "from", from, "err", err)
	}
}
