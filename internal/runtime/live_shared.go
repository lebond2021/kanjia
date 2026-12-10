package runtime

import (
	"context"
	"errors"
	"io"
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
		// The prototype is video only: audio needs its own feed and its own
		// timing, and a half-shared audio path would be worse than none. When
		// the switch is on the player gets picture without sound, which is
		// visible, logged, and not the default.
		Audio:   false,
		LowBand: lowBand,
	}
	client, err := r.tx.Acquire(ctx, p)
	if err != nil {
		return err
	}
	defer client.Close()

	started := time.Now()
	var sent atomic.Int64
	r.log.Info("live: shared viewer attached", "lens", lens, "key", p.Key())
	_, cerr := io.Copy(&countWriter{w: w, n: &sent}, client)
	r.log.Info("live: shared viewer left", "lens", lens,
		"dur_ms", time.Since(started).Milliseconds(), "bytes", sent.Load(), "err", cerr)
	if cerr != nil && ctx.Err() == nil {
		return cerr
	}
	return nil
}

// spawnSharedEncoder starts the one encoder for p and feeds it from its own hub
// subscription. The returned reader is ffmpeg's fragmented MP4 output, which the
// livetx hub fans out to every viewer of the same parameters.
func (r *Runtime) spawnSharedEncoder(ctx context.Context, p livetx.Params) (io.ReadCloser, error) {
	camID, _, ok := strings.Cut(p.Lens, "#")
	if !ok {
		return nil, errors.New("live: lens must look like <camera>#<channel>")
	}
	sub, err := r.hub.SubscribeViewerNoReseed(camID, p.Lens)
	if err != nil {
		return nil, err
	}

	var first media.Frame
	deadline := time.After(6 * time.Second)
wait:
	for {
		select {
		case <-ctx.Done():
			sub.Close()
			return nil, ctx.Err()
		case <-deadline:
			sub.Close()
			return nil, errors.New("live: shared encoder got no keyframe within 6s")
		case ev, ok := <-sub.Events():
			if !ok {
				sub.Close()
				return nil, errors.New("live: shared encoder lost its subscription")
			}
			if ev.Frame.Audio || ev.Reset || len(ev.Frame.Data) == 0 || !ev.Frame.Keyframe {
				continue
			}
			first = ev.Frame
			break wait
		}
	}

	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-flags", "low_delay",
		"-use_wallclock_as_timestamps", "1",
		"-f", p.SrcCodec, "-i", "pipe:0",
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
	args = append(args, "-an", "-f", "mp4",
		"-movflags", "+frag_keyframe+empty_moov+default_base_moof",
		"pipe:1")

	cmd := r.newFFmpeg(ctx, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		sub.Close()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		sub.Close()
		return nil, err
	}
	tail := &liveErrTail{}
	cmd.Stderr = tail
	if err := cmd.Start(); err != nil {
		sub.Close()
		return nil, err
	}
	started := time.Now()
	r.log.Info("live: shared encoder session start", "lens", p.Lens,
		"src", p.SrcCodec, "height", p.Height, "rate", p.Rate, "fps", p.FPS, "low_band", p.LowBand)

	go func() {
		// The subscription lives exactly as long as the encoder: closing it on
		// exit is what lets the hub drop the viewer count and, if this was the
		// last consumer, stop the upstream session.
		defer sub.Close()
		defer stdin.Close()
		sink := newVideoSink(stdin, p.LowBand)
		defer sink.close()
		if _, err := sink.write(first.Data); err != nil {
			return
		}
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-sub.Events():
				if !ok {
					return
				}
				if ev.Reset || ev.Frame.Audio || len(ev.Frame.Data) == 0 {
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
		// a prototype session, not a fault, so it is logged at info level.
		stopped := ctx.Err() != nil
		if msg != "" || (err != nil && !stopped) {
			r.log.Warn("live: shared encoder output", "lens", p.Lens, "err", err, "msg", msg)
		}
		r.log.Info("live: shared encoder session end", "lens", p.Lens,
			"dur_ms", time.Since(started).Milliseconds(), "stopped", stopped)
	}()
	return stdout, nil
}

// newFFmpeg is the single place the live paths build a command, so the shared
// encoder inherits the process settings of the per-viewer one.
func (r *Runtime) newFFmpeg(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, r.cfg.FFmpegPath(), args...)
}
