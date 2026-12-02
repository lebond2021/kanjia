package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"kanjia/internal/runtime"
)

// handleLiveMP4 streams one lens as fragmented MP4. Unless ?codec=h264 is asked
// for, the stream is remuxed instead of transcoded, so a viewer costs almost
// nothing on the NAS CPU.
func (s *Server) handleLiveMP4(w http.ResponseWriter, r *http.Request) {
	lens := strings.TrimSuffix(r.PathValue("lens"), ".mp4")
	if lens == "" {
		writeErr(w, errBadRequest("lens is required"))
		return
	}
	if s.d.Live == nil {
		writeErr(w, errNotFound("no live runtime"))
		return
	}
	q := r.URL.Query()
	opt := runtime.LiveOptions{Codec: strings.ToLower(q.Get("codec"))}
	if opt.Codec == "" {
		// No explicit choice: fall back to the configured default so a plain
		// <video src> in an embedded page does not pull the 4K HEVC stream.
		opt.Codec = s.d.Cfg.Stream.LiveCodec
	}
	if opt.Codec != "" && opt.Codec != "h264" && opt.Codec != "hevc" {
		writeErr(w, errBadRequest("codec must be h264, hevc or empty"))
		return
	}
	if opt.Codec == "hevc" {
		opt.Codec = ""
	}
	if h, err := strconv.Atoi(q.Get("height")); err == nil && h >= 240 && h <= 2160 {
		opt.Height = h
	} else if opt.Codec == "h264" {
		opt.Height = s.d.Cfg.Stream.LiveHeight
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	// Flush headers so the browser starts its media pipeline immediately.
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	if err := s.d.Live.LiveMP4(r.Context(), lens, w, opt); err != nil && r.Context().Err() == nil {
		s.d.Log.Debug("live stream ended", "lens", lens, "err", err)
	}
}
