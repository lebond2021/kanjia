package runtime

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"kanjia/internal/hub"
	"kanjia/internal/media"
)

// audioFeed turns the camera's bare Opus packets into an Ogg stream on a pipe,
// which is how ffmpeg gets a second input. Video still arrives on stdin; the
// audio pipe is handed over as fd 3 via cmd.ExtraFiles.
type audioFeed struct {
	r    *os.File // read end, owned by the ffmpeg process after Start
	w    *os.File
	ogg  *media.OggOpusWriter
	ch   chan media.Frame
	done chan struct{}
	once sync.Once

	log     *slog.Logger
	lens    string
	dropped atomic.Int64
}

func newAudioFeed(serial uint32, log *slog.Logger, lens string) (*audioFeed, error) {
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	a := &audioFeed{
		r:    pr,
		w:    pw,
		ogg:  media.NewOggOpusWriter(pw, serial, 1),
		ch:   make(chan media.Frame, 128),
		done: make(chan struct{}),
		log:  log,
		lens: lens,
	}
	go a.run()
	return a, nil
}

func (a *audioFeed) run() {
	defer close(a.done)
	if err := a.write(func() error { return a.ogg.Header() }); err != nil {
		a.logf("audiofeed: header failed", err, 0)
		return
	}
	n := 0
	var lastPTS int64
	for f := range a.ch {
		samples := opusSamples(lastPTS, f.PTS)
		lastPTS = f.PTS
		if err := a.write(func() error { return a.ogg.WritePacket(f.Data, samples) }); err != nil {
			a.logf("audiofeed: write failed", err, n)
			return
		}
		n++
	}
	_ = a.write(func() error { return a.ogg.Close() })
	if a.log != nil {
		a.log.Info("audiofeed: closed", "lens", a.lens, "packets", n, "dropped", a.dropped.Load())
	}
}

// opusSamples is how far this packet advances the Ogg granule, in 48 kHz
// samples. Each camera packet is 20 ms (960 samples), but frames do get
// dropped under load; counting a fixed 960 per packet then makes the audio
// timeline run slower than the video and the muxer waits for it forever.
// Arrival time is the only clock we have, so use it.
func opusSamples(lastPTS, pts int64) int {
	const def = 960
	if lastPTS <= 0 || pts <= lastPTS {
		return def
	}
	n := int((pts - lastPTS) * 48000 / 1_000_000)
	if n < 120 {
		n = 120
	}
	if n > 4800 {
		n = 4800 // 100 ms: longer than that is a stall, not audio
	}
	return n
}

func (a *audioFeed) logf(msg string, err error, packets int) {
	if a.log != nil {
		a.log.Warn(msg, "lens", a.lens, "packets", packets, "err", err)
	}
}

// write bounds every write: ffmpeg may exit (or stop reading) while we still
// have packets queued, and a blocked pipe write would otherwise hang the
// session teardown forever.
func (a *audioFeed) write(fn func() error) error {
	_ = a.w.SetWriteDeadline(time.Now().Add(2 * time.Second))
	return fn()
}

// push never blocks: a viewer that cannot keep up loses audio, not video.
func (a *audioFeed) push(f media.Frame) {
	select {
	case a.ch <- f:
	default:
		a.dropped.Add(1)
	}
}

func (a *audioFeed) close() {
	a.once.Do(func() {
		close(a.ch)
		select {
		case <-a.done:
		case <-time.After(3 * time.Second):
			// A write is stuck; closing the pipe is what unblocks it.
			_ = a.w.Close()
			<-a.done
		}
		_ = a.w.Close()
	})
}

// collectAudio waits up to wait for the first audio packet, buffering the video
// that arrives meanwhile so the caller can hand both to ffmpeg in order. A lens
// with no microphone simply times out and gets a video-only stream.
func collectAudio(ctx context.Context, sub *hub.Subscriber, wait time.Duration, maxAudio int) (audio, video []media.Frame, ok bool) {
	if wait <= 0 {
		return nil, nil, false
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return audio, video, ok
		case <-timer.C:
			return audio, video, ok
		case ev, more := <-sub.Events():
			if !more {
				return audio, video, ok
			}
			if ev.Reset || len(ev.Frame.Data) == 0 {
				continue
			}
			if ev.Frame.Audio {
				ok = true
				audio = append(audio, ev.Frame)
				if maxAudio > 0 && len(audio) >= maxAudio {
					return audio, video, ok
				}
				continue
			}
			video = append(video, ev.Frame)
		}
	}
}
