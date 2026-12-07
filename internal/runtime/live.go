package runtime

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"kanjia/internal/hub"
	"kanjia/internal/media"
)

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
	sub, err := r.hub.Subscribe(camID, lens)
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
	wantH264 := opt.Codec == "h264"
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-fflags", "nobuffer", "-flags", "low_delay",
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
		args = append(args, r.h264Args(opt.Height, rate, 0)...)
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
	r.log.Debug("live: ffmpeg starting", "lens", lens, "audio", haveAudio,
		"args", strings.Join(args, " "))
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
		_, _ = io.Copy(w, stdout)
		cancel() // client gone or ffmpeg finished
	}()

	if feed != nil {
		for _, f := range audioFirst {
			feed.push(f)
		}
	}
	if _, err := stdin.Write(first.Data); err != nil {
		return err
	}
	for _, f := range pending {
		if _, err := stdin.Write(f.Data); err != nil {
			return err
		}
	}

	// Feed frames until the viewer leaves.
	for {
		select {
		case <-ctx.Done():
			endReason = "client"
			return nil
		case ev, ok := <-sub.Events():
			if !ok {
				endReason = "hub"
				return nil
			}
			if ev.Frame.Audio {
				if feed != nil {
					feed.push(ev.Frame)
				}
				continue
			}
			if ev.Reset || len(ev.Frame.Data) == 0 {
				continue
			}
			if _, err := stdin.Write(ev.Frame.Data); err != nil {
				return nil
			}
		case <-copyDone:
			endReason = "ffmpeg"
			return nil
		}
	}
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
