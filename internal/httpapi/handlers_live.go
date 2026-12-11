package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"kanjia/internal/runtime"
)

// liveWriteBound is how long one response write may stay unanswered before the
// stream is ended. It bounds the socket, not the media: a viewer that keeps
// accepting bytes is never touched, however slow it is. Without it a client
// that stops reading holds an open response forever - the shared path blocks in
// io.Copy and the per-viewer path blocks in ffmpeg's stdout copy, neither of
// which can end on its own.
const liveWriteBound = 15 * time.Second

// deadlineWriter refreshes a write deadline before every write, so the bound
// above measures "no bytes accepted", not "total stream duration".
type deadlineWriter struct {
	w  http.ResponseWriter
	rc *http.ResponseController
	d  time.Duration
}

func (d *deadlineWriter) Write(p []byte) (int, error) {
	// ErrNotSupported is fine (HTTP/2): the connection then simply relies on
	// the runtime-side bound.
	_ = d.rc.SetWriteDeadline(time.Now().Add(d.d))
	return d.w.Write(p)
}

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
	// The headers go out with the audio decision instead of immediately: the
	// player reads X-Live-Audio before it builds its SourceBuffer, and a mime
	// that names an audio codec this lens does not have is rejected on the
	// first append. The runtime calls this once the stream is committed.
	opt.OnAudio = func(hasAudio bool) {
		if hasAudio {
			w.Header().Set("X-Live-Audio", "1")
		} else {
			w.Header().Set("X-Live-Audio", "0")
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	// The small lane is a stream that arrives slowly and in bursts; the player
	// gives it more rope before deciding the picture died.
	opt.OnLane = func(low bool) {
		if low {
			w.Header().Set("X-Live-Lane", "low")
		}
	}
	if err := s.d.Live.LiveMP4(r.Context(), lens,
		&deadlineWriter{w: w, rc: http.NewResponseController(w), d: liveWriteBound},
		opt); err != nil && r.Context().Err() == nil {
		s.d.Log.Debug("live stream ended", "lens", lens, "err", err)
	}
}
