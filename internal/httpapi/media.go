package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"kanjia/internal/runtime"
	"kanjia/internal/store"
)

// handleMedia streams one recorded segment. http.ServeContent gives us Range
// support, conditional requests and 206 responses for the <video> element.
//
// Recordings are HEVC, which many browsers cannot decode without hardware
// support, so ?codec=h264 asks for a live-transcoded fragmented MP4 instead.
func (s *Server) handleMedia(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, errBadRequest("bad segment id"))
		return
	}
	seg, err := s.d.Store.GetSegment(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}

	if r.URL.Query().Get("codec") == "h264" && seg.Codec != "h264" {
		height, _ := strconv.Atoi(r.URL.Query().Get("h"))
		from, _ := strconv.ParseFloat(r.URL.Query().Get("from"), 64)
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Accel-Buffering", "no")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		err := s.d.Live.StreamPlayback(r.Context(), seg.ID, w, runtime.PlayOptions{Height: height, From: from})
		if err != nil && r.Context().Err() == nil {
			s.d.Log.Warn("playback transcode failed", "segment", seg.ID, "err", err)
		}
		return
	}

	serveFile(w, r, seg.Path, time.Hour)
}

// serveFile streams a media file with Range support and a private cache header.
func serveFile(w http.ResponseWriter, r *http.Request, path string, maxAge time.Duration) {
	f, err := os.Open(path)
	if err != nil {
		writeErr(w, errNotFound("segment file is gone"))
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "private, max-age="+strconv.Itoa(int(maxAge.Seconds())))
	http.ServeContent(w, r, filepath.Base(path), st.ModTime(), f)
}

func removeFile(path string) error {
	if path == "" {
		return nil
	}
	err := os.Remove(path)
	if err != nil && os.IsNotExist(err) {
		return nil
	}
	return err
}

// segmentByID is a small helper shared by the media and delete handlers.
func segmentByID(s *store.Store, r *http.Request) (store.Segment, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return store.Segment{}, errBadRequest("bad segment id")
	}
	return s.GetSegment(r.Context(), id)
}
