package httpapi

import (
	"net/http"
	"os"
	"strings"
)

// handleHLS serves the on-disk fMP4 HLS playlist and its segments for one lens.
func (s *Server) handleHLS(w http.ResponseWriter, r *http.Request) {
	lens := r.PathValue("lens")
	name := r.PathValue("file")
	if lens == "" || name == "" {
		writeErr(w, errBadRequest("missing lens or file"))
		return
	}
	path, err := s.d.Live.HLSFile(lens, name)
	if err != nil {
		writeErr(w, err)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeErr(w, errNotFound("hls file missing"))
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeErr(w, err)
		return
	}
	switch {
	case strings.HasSuffix(name, ".m3u8"):
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	case strings.HasSuffix(name, ".m4s"):
		w.Header().Set("Content-Type", "video/iso.segment")
	default:
		w.Header().Set("Content-Type", "video/mp4")
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, st.ModTime(), f)
}
