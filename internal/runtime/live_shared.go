package runtime

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"kanjia/internal/livetx"
	"kanjia/internal/media"
)

// hubCodec reports the codec the hub has seen for a camera. It answers "what is
// the source" without opening a second subscription, which is what the shared
// transcode path needs before it can decide whether anything has to be encoded.
func (r *Runtime) hubCodec(camID string) (string, bool) {
	for _, st := range r.hub.Stats() {
		if st.ID == camID && st.Codec != "" {
			return st.Codec, true
		}
	}
	return "", false
}

// liveRateFor picks the encoder settings that match the height and lane. The
// numbers are the same ones the per-viewer path uses; they live here so both
// paths cannot drift apart.
func liveRateFor(height int, lowBand bool) (rate string, fps int) {
	if lowBand {
		return lowBandRate, lowBandFPS
	}
	switch {
	case height > 0 && height <= 480:
		return "600k", 0
	case height > 720:
		return "2500k", 0
	}
	return "1200k", 0
}

// liveShared serves one viewer from the shared encoder for its lens. The
// authorisation has already happened in the HTTP layer: this only decides which
// encoder output to read.
func (r *Runtime) liveShared(ctx context.Context, camID, lens, srcCodec string, opt LiveOptions, w io.Writer) error {
	lowBand := false
	if cam, err := r.st.GetCamera(ctx, camID); err == nil {
		lowBand = lowBandwidthLane(cam)
	}
	if opt.OnLane != nil {
		opt.OnLane(lowBand)
	}
	if lowBand && (opt.Height == 0 || opt.Height > lowBandHeight) {
		opt.Height = lowBandHeight
	}
	rate, fps := liveRateFor(opt.Height, lowBand)
	p := livetx.Params{
		Lens:     lens,
		SrcCodec: srcCodec,
		Height:   opt.Height,
		Rate:     rate,
		FPS:      fps,
		// Audio is a request here, not a fact: the source decides. When the
		// switch is on and the camera has a microphone, the shared encoder
		// carries sound exactly like the per-viewer one; when it does not, the
		// viewer is told so before the first byte instead of silently losing
		// sound that the per-viewer path would have sent.
		Audio:   r.cfg.Storage.Audio,
		LowBand: lowBand,
	}
	client, err := r.tx.Acquire(ctx, p)
	if err != nil {
		return err
	}
	defer client.Close()

	// The header has to be flushed before any byte, so the audio answer is
	// resolved first. It is the same question the per-viewer path answers with
	// collectAudio, just answered once for every viewer of this encoder.
	audio, aerr := client.Audio(ctx)
	if aerr != nil {
		return aerr
	}
	if opt.OnAudio != nil {
		opt.OnAudio(audio)
	}

	started := time.Now()
	var sent atomic.Int64
	r.log.Info("live: shared viewer attached", "lens", lens, "key", p.Key(), "audio", audio)
	copied, cerr := copyBounded(ctx, &countWriter{w: w, n: &sent}, client)
	r.log.Info("live: shared viewer left", "lens", lens,
		"dur_ms", time.Since(started).Milliseconds(), "bytes", sent.Load(),
		"bytes", copied, "audio", audio, "err", cerr)
	if cerr != nil && ctx.Err() == nil {
		return cerr
	}
	return nil
}

// errWriteStalled marks a viewer that stopped accepting bytes. It is not a
// media failure: the share is fine, this one client is not reading.
var errWriteStalled = errors.New("live: the viewer stopped accepting bytes")

// copyBounded copies src to dst with an inactivity bound on the write side.
//
// The shared encoder fans out to every viewer, so a slow client cannot be
// allowed to block the producer - and it must not hold an open response forever
// either. A write that has not completed within liveStallBound ends the stream
// so the client reconnects onto a fresh keyframe instead of staring at a frozen
// picture that no headless player can tell from a dead camera.
func copyBounded(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	return copyBoundedWithin(ctx, dst, src, liveStallBound)
}

// copyBoundedWithin is copyBounded with an explicit bound, so a test can prove
// the behaviour in milliseconds instead of waiting for the real fifteen seconds.
func copyBoundedWithin(ctx context.Context, dst io.Writer, src io.Reader, bound time.Duration) (int64, error) {
	buf := make([]byte, 32<<10)
	var total int64
	for {
		n, rerr := src.Read(buf)
		if n > 0 {
			done := make(chan struct{})
			var wn int
			var werr error
			chunk := buf[:n]
			go func() {
				defer close(done)
				wn, werr = dst.Write(chunk)
			}()
			timer := time.NewTimer(bound)
			select {
			case <-done:
				timer.Stop()
				total += int64(wn)
				if werr != nil {
					return total, werr
				}
			case <-timer.C:
				return total, errWriteStalled
			case <-ctx.Done():
				timer.Stop()
				return total, ctx.Err()
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return total, nil
			}
			return total, rerr
		}
	}
}

// spawnSharedEncoder starts the one encoder for p and feeds it from its own hub
// subscription. The returned reader is ffmpeg's fragmented MP4 output, which the
// livetx hub fans out to every viewer of the same parameters; the bool says
// whether that output also carries sound.
func (r *Runtime) spawnSharedEncoder(ctx context.Context, p livetx.Params) (io.ReadCloser, bool, error) {
	camID, _, ok := strings.Cut(p.Lens, "#")
	if !ok {
		return nil, false, errors.New("live: lens must look like <camera>#<channel>")
	}
	sub, err := r.hub.SubscribeViewerNoReseed(camID, p.Lens)
	if err != nil {
		return nil, false, err
	}

	var first media.Frame
	deadline := time.After(6 * time.Second)
wait:
	for {
		select {
		case <-ctx.Done():
			sub.Close()
			return nil, false, ctx.Err()
		case <-deadline:
			sub.Close()
			return nil, false, errors.New("live: shared encoder got no keyframe within 6s")
		case ev, ok := <-sub.Events():
			if !ok {
				sub.Close()
				return nil, false, errors.New("live: shared encoder lost its subscription")
			}
			if ev.Frame.Audio || ev.Reset || len(ev.Frame.Data) == 0 || !ev.Frame.Keyframe {
				continue
			}
			first = ev.Frame
			break wait
		}
	}

	// Audio rides the same subscription and is muxed by the same ffmpeg, so
	// every viewer of this encoder gets the same sound it would have got on its
	// own process. Waiting for one packet is what tells "no microphone" from
	// "microphone that has not spoken yet".
	var audioFirst, pending []media.Frame
	haveAudio := false
	if p.Audio {
		audioFirst, pending, haveAudio = collectAudio(ctx, sub, 500*time.Millisecond, 50)
	}

	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-flags", "low_delay",
		"-use_wallclock_as_timestamps", "1",
		"-f", p.SrcCodec, "-i", "pipe:0",
	}
	if haveAudio {
		args = append(args, "-f", "ogg", "-i", "pipe:3")
	}
	if p.LowBand {
		args = append(args,
			"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency",
			"-pix_fmt", "yuv420p", "-g", "30", "-profile:v", "high",
			"-vf", "scale=-2:'min("+itoa(int64(lowBandHeight))+",ih)'",
			"-b:v", p.Rate, "-maxrate", p.Rate, "-bufsize", p.Rate,
			"-r", itoa(int64(p.FPS)))
	} else {
		args = append(args, r.h264Args(p.Height, p.Rate, p.FPS)...)
	}
	if haveAudio {
		args = append(args, "-map", "0:v:0", "-map", "1:a:0",
			"-c:a", "aac", "-b:a", "64k", "-ar", "48000", "-ac", "1")
	} else {
		args = append(args, "-an")
	}
	args = append(args, "-f", "mp4",
		"-movflags", "+frag_keyframe+empty_moov+default_base_moof",
		"pipe:1")

	cmd := r.newFFmpeg(ctx, args...)
	var feed *audioFeed
	if haveAudio {
		feed, err = newAudioFeed(uint32(time.Now().UnixNano()), r.log, p.Lens)
		if err != nil {
			sub.Close()
			return nil, false, err
		}
		cmd.ExtraFiles = []*os.File{feed.r}
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		sub.Close()
		if feed != nil {
			feed.close()
		}
		return nil, false, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		sub.Close()
		if feed != nil {
			feed.close()
		}
		return nil, false, err
	}
	tail := &liveErrTail{}
	cmd.Stderr = tail
	if err := cmd.Start(); err != nil {
		sub.Close()
		if feed != nil {
			feed.close()
		}
		return nil, false, err
	}
	started := time.Now()
	r.log.Info("live: shared encoder session start", "lens", p.Lens,
		"src", p.SrcCodec, "height", p.Height, "rate", p.Rate, "fps", p.FPS,
		"low_band", p.LowBand, "audio", haveAudio)
	if feed != nil {
		_ = feed.r.Close() // ffmpeg holds the duplicate
	}

	go func() {
		// The subscription lives exactly as long as the encoder: closing it on
		// exit is what lets the hub drop the viewer count and, if this was the
		// last consumer, stop the upstream session.
		defer sub.Close()
		defer stdin.Close()
		if feed != nil {
			defer feed.close()
			for _, f := range audioFirst {
				feed.push(f)
			}
		}
		sink := newVideoSink(stdin, p.LowBand)
		defer sink.close()
		if _, err := sink.write(first.Data); err != nil {
			return
		}
		for _, f := range pending {
			if f.Audio || len(f.Data) == 0 {
				continue
			}
			if _, err := sink.write(f.Data); err != nil {
				return
			}
		}
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-sub.Events():
				if !ok {
					return
				}
				if ev.Reset || len(ev.Frame.Data) == 0 {
					continue
				}
				if ev.Frame.Audio {
					if feed != nil {
						feed.push(ev.Frame)
					}
					continue
				}
				if _, err := sink.write(ev.Frame.Data); err != nil {
					return
				}
			}
		}
	}()
	go func() {
		<-ctx.Done()
		_ = cmd.Process.Kill()
	}()
	go func() {
		err := cmd.Wait()
		msg := strings.TrimSpace(tail.String())
		// A shared encoder that is stopped on purpose (no viewers left) is
		// killed, which surfaces as "signal: killed". That is the normal end of
		// a session, not a fault, so it is logged at info level.
		stopped := ctx.Err() != nil
		if msg != "" || (err != nil && !stopped) {
			r.log.Warn("live: shared encoder output", "lens", p.Lens, "err", err, "msg", msg)
		}
		r.log.Info("live: shared encoder session end", "lens", p.Lens,
			"dur_ms", time.Since(started).Milliseconds(), "stopped", stopped)
	}()
	return stdout, haveAudio, nil
}

// newFFmpeg is the single place the live paths build a command, so the shared
// encoder inherits the process settings of the per-viewer one.
func (r *Runtime) newFFmpeg(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, r.cfg.FFmpegPath(), args...)
}
