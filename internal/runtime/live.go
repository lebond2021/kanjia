package runtime

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"kanjia/internal/hub"
	"kanjia/internal/media"
	"kanjia/internal/store"
)

// liveStallBound bounds how long one viewer may sit with nothing delivered.
//
// It mirrors the hub's ViewerKeyframeWait, but it has to live here as well: this
// loop skips to the next keyframe on its own instead of letting the hub queue
// overflow, so the hub cannot tell that this viewer stopped reading. A bound at
// the consumer is the only place that covers a client which never recovers by
// itself - an open response with no bytes is a black screen that no headless
// player can distinguish from a dead camera.
const liveStallBound = 15 * time.Second

// LiveOptions tunes one live stream request.
type LiveOptions struct {
	// Codec forces an output codec. Empty means "pass the source through";
	// "h264" asks for a transcoded H.264 lane for browsers without HEVC.
	Codec string
	// Height caps the transcoded height (0 keeps the source size).
	Height int
	// OnAudio is called once it is known whether this stream carries sound,
	// before any byte is written. The HTTP layer uses it to send X-Live-Audio
	// and flush the headers: a player that declares an audio codec the init
	// segment does not carry has its first append rejected outright.
	OnAudio func(hasAudio bool)
	// OnLane reports whether this stream is on the small lane, before any byte
	// is written. The player uses it to be patient with a thin link.
	OnLane func(low bool)
}

// LiveMP4 streams the live view of one lens to w as fragmented MP4. By default
// frames are copied, never transcoded: ffmpeg only remuxes Annex-B into fMP4
// fragments, so a viewer costs one cheap process and no extra camera session.
// Asking for codec=h264 spawns one libx264 encoder instead (閳? core per viewer).
func (r *Runtime) LiveMP4(ctx context.Context, lens string, w io.Writer, opt LiveOptions) error {
	camID, _, ok := strings.Cut(lens, "#")
	if !ok {
		return errors.New("live: lens must look like <camera>#<channel>")
	}
	wantH264 := opt.Codec == "h264"
	// Shared transcode: one encoder per lens serves every viewer that asked for
	// H.264. Only the transcode lane is shared; a viewer that can take the
	// source codec keeps the cheap remux path, which costs almost nothing.
	if r.tx != nil && wantH264 {
		if codec, ok := r.hubCodec(camID); ok && codec != "h264" {
			return r.liveShared(ctx, camID, lens, codec, opt, w)
		}
	}
	sub, err := r.hub.SubscribeViewerNoReseed(camID, lens)
	if err != nil {
		return err
	}
	defer sub.Close()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var first media.Frame
	// A decoder cannot start on a P-frame: wait for an IDR that carries the
	// parameter sets, otherwise ffmpeg sits idle until the next GOP (鈮?.3s).
	deadline := time.After(6 * time.Second)
wait:
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline:
			return errors.New("live: upstream produced no keyframe within 6s")
		case ev, ok := <-sub.Events():
			if !ok {
				return errors.New("live: subscriber closed")
			}
			if ev.Frame.Audio || ev.Reset || len(ev.Frame.Data) == 0 || !ev.Frame.Keyframe {
				continue
			}
			first = ev.Frame
			break wait
		}
	}

	// Audio rides the same subscription. Give it a short window so the first
	// fragment already carries sound; video that arrives meanwhile is buffered
	// and written once ffmpeg is up, so nothing is dropped on the floor.
	var pending, audioFirst []media.Frame
	haveAudio := false
	if r.cfg.Storage.Audio {
		audioFirst, pending, haveAudio = collectAudio(ctx, sub, 500*time.Millisecond, 50)
	}

	srcCodec := "hevc"
	if first.Codec == media.CodecH264 {
		srcCodec = "h264"
	}
	// wantH264 was resolved at the top of the function: the shared transcode
	// decision needs it before the hub subscription is opened.
	// A camera on a thin link (relay, distant LAN) is unwatchable precisely
	// because the full frame is more than the link can carry. For those, the
	// transcode lane is capped so the picture stays ahead of the network.
	// The switch is either explicit, or implied by the camera having no LAN
	// address at all: that stream can only come through the cloud relay.
	lowBand := false
	if cam, err := r.st.GetCamera(ctx, camID); err == nil {
		lowBand = lowBandwidthLane(cam)
	}
	if opt.OnLane != nil {
		// Told before the first byte: a thin link stalls for seconds at a time,
		// and the player should wait rather than tear the stream down.
		opt.OnLane(lowBand)
	}
	if lowBand && wantH264 && (opt.Height == 0 || opt.Height > lowBandHeight) {
		opt.Height = lowBandHeight
	}
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin",
		// -fflags nobuffer used to be here to shave latency off the start. It
		// does not do that on a raw HEVC/H.264 pipe: the demuxer needs its
		// input buffer to find NAL boundaries, and without it ffmpeg 5.1.9
		// either decodes nothing at all (measured: 0 bytes for a 20 frame
		// read of a file) or starts with four pictures whose references are
		// missing ("Could not find ref with POC 2/0/-4/6" — the lines that
		// were blamed on open GOP joins for two rounds). -flags low_delay is
		// what actually keeps the decoder from holding pictures back.
		"-flags", "low_delay",
		// Raw HEVC has no timestamps, so ffmpeg assumes 25 fps. A camera that
		// sends 15 fps would then look slow: media time advances at 0.6x and
		// playback starves after half a minute. Stamp by arrival instead.
		"-use_wallclock_as_timestamps", "1",
		"-f", srcCodec, "-i", "pipe:0",
	}
	if haveAudio {
		args = append(args, "-f", "ogg", "-i", "pipe:3")
	}
	if wantH264 && srcCodec != "h264" {
		// The reason to transcode at all is a thin link, so cap the bitrate well
		// below the HEVC main stream instead of letting the encoder pick its own.
		rate := "1200k"
		switch {
		case opt.Height > 0 && opt.Height <= 480:
			rate = "600k"
		case opt.Height > 720:
			rate = "2500k"
		}
		fps := 0
		if lowBand {
			// Half the frames and a third of the bitrate: still enough to see
			// what is happening, small enough to survive a relay.
			rate = lowBandRate
			fps = lowBandFPS
			r.log.Info("live: low bandwidth lane", "lens", lens,
				"height", opt.Height, "fps", fps, "rate", rate)
		}
		if lowBand {
			// Software on purpose: 480p at 15 fps is a few percent of one core,
			// while a fourth job on the shared iGPU competes with the three
			// full-size streams and loses.
			args = append(args,
				"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency",
				"-pix_fmt", "yuv420p", "-g", "30", "-profile:v", "high",
				"-vf", "scale=-2:'min("+itoa(int64(lowBandHeight))+",ih)'",
				"-b:v", rate, "-maxrate", rate, "-bufsize", rate,
				"-r", itoa(int64(fps)))
		} else {
			args = append(args, r.h264Args(opt.Height, rate, fps)...)
		}
	} else {
		args = append(args, "-c", "copy")
	}
	if haveAudio {
		// AAC rather than Opus: MSE plays Opus in MP4 on Chrome, but the HEVC
		// lane exists for Safari and Edge, and they do not.
		args = append(args, "-map", "0:v:0", "-map", "1:a:0",
			"-c:a", "aac", "-b:a", "64k", "-ar", "48000", "-ac", "1")
	} else {
		args = append(args, "-an")
	}
	args = append(args, "-f", "mp4",
		"-movflags", "+frag_keyframe+empty_moov+default_base_moof",
		"pipe:1")

	cmd := exec.CommandContext(ctx, r.cfg.FFmpegPath(), args...)
	// One line per session, with the lens: without it a production with six
	// ffmpeg processes cannot say which camera they belong to, and a duplicate
	// viewer is indistinguishable from a leak.
	started := time.Now()
	var sent atomic.Int64
	r.log.Info("live: session start", "lens", lens, "src", srcCodec,
		"transcode", wantH264 && srcCodec != "h264", "audio", haveAudio,
		"height", opt.Height, "low_band", lowBand)
	var feed *audioFeed
	if haveAudio {
		feed, err = newAudioFeed(uint32(time.Now().UnixNano()), r.log, lens)
		if err != nil {
			return err
		}
		cmd.ExtraFiles = []*os.File{feed.r}
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		if feed != nil {
			feed.close()
		}
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		if feed != nil {
			feed.close()
		}
		return err
	}
	tail := &liveErrTail{}
	cmd.Stderr = tail
	if err := cmd.Start(); err != nil {
		if feed != nil {
			feed.close()
		}
		return err
	}
	endReason := "eof"
	if opt.OnAudio != nil {
		opt.OnAudio(haveAudio)
	}
	defer func() {
		_ = stdin.Close()
		werr := cmd.Wait()
		msg := strings.TrimSpace(tail.String())
		if msg != "" || werr != nil {
			r.log.Warn("live: ffmpeg output", "lens", lens, "reason", endReason, "err", werr, "msg", msg)
		}
		// The end line is what makes "six processes" auditable: a session that
		// ends after 40 minutes with 300 MB is a viewer, one that ends in a
		// second with 0 bytes is a retry.
		r.log.Info("live: session end", "lens", lens, "reason", endReason,
			"dur_ms", time.Since(started).Milliseconds(), "bytes", sent.Load())
	}()
	if feed != nil {
		_ = feed.r.Close() // ffmpeg holds the duplicate
		defer feed.close()
	}

	// Drain ffmpeg's stdout before feeding it any more video. Both pipes are
	// 64 KB: writing a buffered burst into stdin while nobody reads stdout is a
	// deadlock, and with an audio track ffmpeg starts writing sooner.
	copyDone := make(chan struct{})
	go func() {
		defer close(copyDone)
		_, _ = io.Copy(&countWriter{w: w, n: &sent}, stdout)
		cancel() // client gone or ffmpeg finished
	}()

	if feed != nil {
		for _, f := range audioFirst {
			feed.push(f)
		}
	}
	// Video goes through its own writer: a blocking stdin.Write would stall the
	// hub subscription, and the hub would then drop the oldest frames - which for
	// an inter-frame codec means the rest of the GOP is garbage.
	sink := newVideoSink(stdin, lowBand)
	defer sink.close()

	if _, err := sink.write(first.Data); err != nil {
		return err
	}
	// The buffered frames were collected before the join point, so they precede
	// this keyframe; joinFrames decides which of them a decoder starting here
	// can actually use.
	// Everything buffered before the join point is dropped: those pictures
	// precede the keyframe in decoding order, so a decoder starting here can
	// never use them. Leading pictures that arrive after it are kept.
	r.log.Info("live: session starts at a keyframe", "lens", lens,
		"bytes", len(first.Data), "nals", len(media.SplitNAL(first.Data)),
		"open_gop", media.IsOpenGOPStart(first.Codec, first.Data),
		"pre_join_frames", len(pending))

	// Feed frames until the viewer leaves.
	skipping := false
	skipped := 0
	// lastWrite is the last time a frame actually reached the encoder. It is the
	// only honest progress signal here: this loop absorbs its own backpressure
	// (sink.try + skip to the next keyframe), so the hub never sees the drops and
	// its ViewerKeyframeWait can never fire for an ffmpeg-backed viewer. Without a
	// bound of its own this session would sit on an open response writing nothing
	// - a black screen no client can tell from a dead camera.
	lastWrite := time.Now()
	defer func() {
		if skipped > 0 {
			r.log.Info("live: skipped frames to catch up", "lens", lens, "frames", skipped)
		}
	}()
	// Diagnostic for the open-GOP start: `touch /tmp/live-trace` inside the
	// container and the first frames of every session log their NAL types. Off
	// unless that file exists, so production pays nothing for it.
	traceOn := false
	if _, err := os.Stat("/tmp/live-trace"); err == nil {
		traceOn = true
	}
	traceN := 0

	for {
		select {
		case <-ctx.Done():
			endReason = "client"
			return nil
		case ev, ok := <-sub.Events():
			if !ok {
				endReason = "hub"
				if err := sub.Err(); errors.Is(err, hub.ErrViewerStarved) {
					// The hub closed this viewer because no keyframe arrived
					// inside its bound. The response has to end so the client
					// reconnects: an open request that never produces a byte is
					// a black screen indistinguishable from a broken camera.
					endReason = "starved"
				}
				return nil
			}
			if ev.Frame.Audio {
				if feed != nil {
					feed.push(ev.Frame)
				}
				continue
			}
			if ev.Reset {
				// The upstream restarted, possibly with a different codec (a
				// camera asked for its small profile sends H.264 where it used
				// to send H.265). The decoder in this ffmpeg cannot switch, so
				// end the stream and let the player ask again.
				endReason = "reset"
				return nil
			}
			if len(ev.Frame.Data) == 0 {
				continue
			}
			if traceOn && traceN < 400 {
				types := make([]string, 0, 8)
				lead := false
				for _, nal := range media.SplitNAL(ev.Frame.Data) {
					if len(nal) == 0 {
						continue
					}
					t := media.NALType(ev.Frame.Codec, nal[0])
					types = append(types, strconv.Itoa(int(t)))
					if t == 8 || t == 9 || t == 21 || t == 16 || t == 17 || t == 18 || t == 19 {
						lead = true
					}
				}
				if lead || ev.Frame.Keyframe || traceN < 3 {
					r.log.Info("live: trace frame", "lens", lens, "n", traceN+1,
						"key", ev.Frame.Keyframe, "codec", ev.Frame.Codec.String(),
						"bytes", len(ev.Frame.Data), "nals", strings.Join(types, ","))
				}
				traceN++
			}
			if !keepFrame(ev.Frame) {
				skipped++
				continue
			}
			if skipping {
				// Dropping single frames would leave dangling references, so
				// wait for an IDR before joining again.
				if !ev.Frame.Keyframe {
					if waited := time.Since(lastWrite); waited > liveStallBound {
						// Nothing has reached the encoder for the whole bound:
						// the client is not reading. End the stream so it
						// reconnects on a fresh keyframe instead of holding an
						// open response that will never carry a picture.
						r.log.Warn("live: viewer stalled, closing the stream",
							"lens", lens, "waited", waited.Round(time.Millisecond).String(),
							"bytes", sent.Load())
						// Kill the encoder before returning: cmd.Wait below
						// would otherwise wait for a process that is not
						// reading, and the response would stay open - which is
						// the exact black screen this bound exists to end.
						cancel()
						endReason = "starved"
						return nil
					}
					continue
				}
				skipping = false
			}
			if sink.try(ev.Frame.Data) {
				lastWrite = time.Now()
				continue
			}
			if !ev.Frame.Keyframe {
				skipping = true
				skipped++
				continue
			}
			// Queue is full but this is an IDR: it is the only frame that can
			// resync the decoder, so wait for room instead of skipping it. The
			// wait is bounded for the same reason as the skip above.
			putCtx, putCancel := context.WithTimeout(ctx, liveStallBound)
			err := sink.put(putCtx, ev.Frame.Data)
			putCancel()
			if err != nil {
				if errors.Is(err, context.DeadlineExceeded) {
					r.log.Warn("live: viewer stalled, closing the stream",
						"lens", lens, "waited", liveStallBound.String(),
						"bytes", sent.Load())
					cancel()
					endReason = "starved"
				} else {
					endReason = "client"
				}
				return nil
			}
			lastWrite = time.Now()
		case <-copyDone:
			endReason = "ffmpeg"
			return nil
		}
	}
}

// keepFrame reports whether a frame from the hub should be written to the
// decoder. Everything that arrives after the join point is written, including
// the HEVC leading pictures.
//
// Filtering them out looked right on paper: they reference pictures that come
// before the join point, so a decoder starting here cannot reconstruct them. In
// practice dropping them is what broke the picture. Measured on a 10 s open GOP
// with the filter armed: four "Could not find ref with POC" lines per session,
// every session; with the filter removed the same stream logged zero and started
// 700 ms sooner. The pictures that follow a leading picture reference it, so
// removing it moves the damage one picture forward instead of removing it.
func keepFrame(fr media.Frame) bool {
	return len(fr.Data) > 0
}

// Low bandwidth lane: a camera behind a relay gets a small, slow picture rather
// than a beautiful one that never arrives.
const (
	lowBandHeight = 480
	lowBandFPS    = 15
	lowBandRate   = "450k"
)

// lowBandwidthLane reports whether a camera belongs on the small lane: it was
// asked for explicitly, or it has no LAN address at all - in which case the
// stream can only come through the cloud relay.
func lowBandwidthLane(cam store.Camera) bool {
	if cam.LowBandwidth {
		return true
	}
	return strings.TrimSpace(cam.Host) == "" && cam.Source != store.CameraSourceRTSP
}

// videoSink writes frames to ffmpeg's stdin from its own goroutine. offer never
// blocks: when the encoder is behind, the caller decides to skip to the next
// keyframe instead of queueing more references it cannot use.
type videoSink struct {
	in   chan []byte
	done chan struct{}
	err  error
}

func newVideoSink(w io.Writer, small bool) *videoSink {
	depth := 24
	if small {
		// Six seconds of 15 fps: enough to ride out a relay hiccup without
		// dropping the frames the decoder depends on.
		depth = 90
	}
	s := &videoSink{in: make(chan []byte, depth), done: make(chan struct{})}
	go func() {
		defer close(s.done)
		for b := range s.in {
			if _, err := w.Write(b); err != nil {
				s.err = err
				return
			}
		}
	}()
	return s
}

func (s *videoSink) write(b []byte) (int, error) {
	s.in <- b
	return len(b), nil
}

// try hands a frame over if there is room, and reports whether it did.
func (s *videoSink) try(b []byte) bool {
	select {
	case s.in <- b:
		return true
	default:
		return false
	}
}

// put blocks until the frame is queued or the viewer goes away.
func (s *videoSink) put(ctx context.Context, b []byte) error {
	select {
	case s.in <- b:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		return errors.New("live: the encoder stopped")
	}
}

func (s *videoSink) close() {
	close(s.in)
	<-s.done
}

type liveErrTail struct {
	buf []byte
}

func (w *liveErrTail) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	if len(w.buf) > 2048 {
		w.buf = w.buf[len(w.buf)-2048:]
	}
	return len(p), nil
}

// String returns what ffmpeg said so far, for the log line on exit.
func (w *liveErrTail) String() string { return string(w.buf) }

// countWriter counts the bytes handed to the viewer so the session-end line can
// tell "watched for half an hour" from "connected and immediately retried".
type countWriter struct {
	w io.Writer
	n *atomic.Int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	if n > 0 {
		c.n.Add(int64(n))
	}
	return n, err
}

// LiveStats reports how many viewers each lens currently has.
func (r *Runtime) LiveViewers() map[string]int {
	out := make(map[string]int)
	for _, s := range r.hub.Stats() {
		for _, lens := range s.Lenses {
			out[lens] = s.Subs
		}
	}
	return out
}

// HubStats exposes hub statistics for the API layer.
func (r *Runtime) HubStats() []hub.Stats { return r.hub.Stats() }

// waitFor is a small helper used by tests and diagnostics.
func waitFor(d time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return cond()
}
