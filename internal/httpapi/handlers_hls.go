package httpapi

import (
	"net/http"
	"os"
	"strconv"
	"strings"

	"kanjia/internal/runtime"
)

// hlsProfileFromQuery reads ?codec=h264&height=720. Anything else means "copy
// the source through", which is what the browser player asks for.
func hlsProfileFromQuery(r *http.Request) (runtime.HLSProfile, error) {
	q := r.URL.Query()
	switch strings.ToLower(strings.TrimSpace(q.Get("codec"))) {
	case "", "copy", "source":
		return runtime.HLSProfile{}, nil
	case "h264", "avc":
	default:
		return runtime.HLSProfile{}, errBadRequest("codec must be h264 or copy")
	}
	h := 720
	if v, err := strconv.Atoi(q.Get("height")); err == nil {
		if v < 240 || v > 2160 {
			return runtime.HLSProfile{}, errBadRequest("height must be 240..2160")
		}
		h = v
	}
	return runtime.HLSProfile{Codec: "h264", Height: h}, nil
}

// handleHLS serves the on-disk fMP4 HLS playlist and its segments for one lens.
func (s *Server) handleHLS(w http.ResponseWriter, r *http.Request) {
	lens := r.PathValue("lens")
	name := r.PathValue("file")
	if lens == "" || name == "" {
		writeErr(w, errBadRequest("missing lens or file"))
		return
	}
	profile, err := hlsProfileFromQuery(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	path, err := s.d.Live.HLSFile(lens, name, profile)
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
