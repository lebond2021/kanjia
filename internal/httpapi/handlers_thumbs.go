package httpapi

import (
	"net/http"
	"strconv"

	"kanjia/internal/runtime"
)

// handleThumbStrip serves one horizontal JPEG of sampled frames for the
// playback timeline: `cols` cells, each `cell_ms` of wall clock.
//
// It is an image endpoint rather than JSON because the page paints it as the
// background of a strip: one request per day, cached by the browser for five
// minutes, no per-frame round trips while the cursor moves.
func (s *Server) handleThumbStrip(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lens := q.Get("lens")
	if lens == "" {
		writeErr(w, errBadRequest("lens is required"))
		return
	}
	from, err := strconv.ParseInt(q.Get("from"), 10, 64)
	if err != nil {
		writeErr(w, errBadRequest("from must be milliseconds since the epoch"))
		return
	}
	to, err := strconv.ParseInt(q.Get("to"), 10, 64)
	if err != nil {
		writeErr(w, errBadRequest("to must be milliseconds since the epoch"))
		return
	}
	cols, _ := strconv.Atoi(q.Get("cols"))

	spec, err := runtime.NormalizeStrip(runtime.StripSpec{Lens: lens, FromMS: from, ToMS: to, Cols: cols})
	if err != nil {
		writeErr(w, errBadRequest(err.Error()))
		return
	}
	if s.d.Live == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok": false, "error": "runtime is not available", "code": "runtime_unavailable",
		})
		return
	}
	st, err := s.d.Live.ThumbStrip(r.Context(), spec)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("X-Strip-Cols", strconv.Itoa(st.Cols))
	w.Header().Set("X-Strip-Cell-Ms", strconv.FormatInt(st.CellMS, 10))
	// A strip served from cache does not carry a frame count (nobody counted
	// without decoding it), so the header is omitted rather than reported as 0.
	if st.Frames > 0 {
		w.Header().Set("X-Strip-Frames", strconv.Itoa(st.Frames))
	}
	if st.Cached {
		w.Header().Set("X-Strip-Cached", "1")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(st.JPEG)
}
