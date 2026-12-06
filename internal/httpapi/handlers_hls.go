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

// hlsProfileFromPath reads the profile out of the URL path. A player resolves
// "seg0.m4s" against the media URL and drops its query string, so a profile
// that lives in ?codec=… would only apply to the playlist itself: the segment
// requests would fall back to the copy variant and a phone would get HEVC.
// Keeping it in the path makes every relative request inherit it.
//
//	/hls/<lens>/h264-720/index.m3u8
//	/hls/<lens>/copy/index.m3u8
func hlsProfileFromPath(p string) (runtime.HLSProfile, error) {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "", "copy", "source":
		return runtime.HLSProfile{}, nil
	case "h264", "avc":
		return runtime.HLSProfile{Codec: "h264", Height: 720}, nil
	}
	kind, num, ok := strings.Cut(strings.ToLower(strings.TrimSpace(p)), "-")
	if !ok || (kind != "h264" && kind != "avc") {
		return runtime.HLSProfile{}, errBadRequest("profile must be copy or h264-<height>")
	}
	h, err := strconv.Atoi(num)
	if err != nil || h < 240 || h > 2160 {
		return runtime.HLSProfile{}, errBadRequest("profile height must be 240..2160")
	}
	return runtime.HLSProfile{Codec: "h264", Height: h}, nil
}

// handleHLSProfile serves /hls/{lens}/{profile}/{file}.
func (s *Server) handleHLSProfile(w http.ResponseWriter, r *http.Request) {
	profile, err := hlsProfileFromPath(r.PathValue("profile"))
	if err != nil {
		writeErr(w, err)
		return
	}
	s.serveHLS(w, r, profile)
}

// handleHLS serves the on-disk fMP4 HLS playlist and its segments for one lens.
func (s *Server) handleHLS(w http.ResponseWriter, r *http.Request) {
	profile, err := hlsProfileFromQuery(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.serveHLS(w, r, profile)
}

func (s *Server) serveHLS(w http.ResponseWriter, r *http.Request, profile runtime.HLSProfile) {
	lens := r.PathValue("lens")
	name := r.PathValue("file")
	if lens == "" || name == "" {
		writeErr(w, errBadRequest("missing lens or file"))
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
