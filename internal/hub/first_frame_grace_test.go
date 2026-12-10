package hub

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"kanjia/internal/media"
)

// lateUpstream opens successfully, says nothing for a while and then delivers
// frames. That is an ordinary camera with a long keyframe interval: the session
// is healthy from the transport's point of view, the first IDR is simply not
// due yet.
type lateUpstream struct {
	delay time.Duration
	lens  string
}

func (u *lateUpstream) Run(ctx context.Context, emit func(media.Frame)) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(u.delay):
	}
	lens := u.lens
	if lens == "" {
		lens = "cam#0"
	}
	for i := 0; ; i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		emit(media.Frame{
			Codec:    media.CodecH265,
			Keyframe: i%5 == 0,
			PTS:      int64(i) * 1000,
			Seq:      uint32(i),
			Lens:     lens,
			Data:     []byte{byte(i), 0x01, 0x02},
		})
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (u *lateUpstream) Close() error { return nil }

// A session that has not delivered its first frame yet must get a longer budget
// than a stalled one. Before this split the stall watchdog measured from the
// session start (lastFrame is seeded there for the outage measurement), so a
// camera whose keyframe interval equals the stall threshold reconnected in a
// loop and never showed a picture: measured in the lab with a 10 s GOP against
// the 10 s watchdog, both streams cycling "no frames, forcing reconnect".
func TestFirstFrameGetsItsOwnGracePeriod(t *testing.T) {
	var opens atomic.Int64
	h := New(Options{
		Logger:     quiet,
		QueueSize:  64,
		StallAfter: 500 * time.Millisecond,
		Backoff:    []time.Duration{10 * time.Millisecond},
		BackoffCap: 10 * time.Millisecond,
	})
	h.Register("cam", func() (Upstream, error) {
		opens.Add(1)
		return &lateUpstream{delay: 1200 * time.Millisecond}, nil
	})
	t.Cleanup(h.Close)

	sub, err := h.Subscribe("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()

	var frames int
	deadline := time.Now().Add(2600 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-sub.Events():
			frames++
		case <-time.After(50 * time.Millisecond):
		}
	}

	if n := opens.Load(); n != 1 {
		t.Fatalf("upstream opened %d times, want 1: a session waiting for its "+
			"first keyframe is not stalled", n)
	}
	if frames == 0 {
		t.Fatal("no frame arrived after the first keyframe was due")
	}
}

// The grace must not turn into a permanent free pass: a session that never
// delivers anything still has to be replaced.
func TestASessionThatNeverDeliversIsStillReplaced(t *testing.T) {
	var opens atomic.Int64
	h := New(Options{
		Logger:     quiet,
		QueueSize:  64,
		StallAfter: 100 * time.Millisecond,
		Backoff:    []time.Duration{10 * time.Millisecond},
		BackoffCap: 10 * time.Millisecond,
	})
	h.Register("cam", func() (Upstream, error) {
		opens.Add(1)
		return &fakeUpstream{silentFor: time.Hour}, nil
	})
	t.Cleanup(h.Close)

	sub, err := h.Subscribe("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()

	waitFor(t, "the silent session to be replaced", func() bool {
		return opens.Load() >= 2
	}, 6*time.Second)
}
