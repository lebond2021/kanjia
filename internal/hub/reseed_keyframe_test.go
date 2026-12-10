package hub

import (
	"sync/atomic"
	"testing"
	"time"

	"kanjia/internal/media"
)

// The GOP cache is filled front-first: once the byte ceiling is reached the
// remaining frames of that GOP are simply not cached, so the cache always starts
// at a keyframe -- unless the ceiling rejected the keyframe itself. In that case
// a "reseed" would deliver mid-GOP pictures and then clear the behind flag,
// which marks a viewer healthy while its screen stays broken. It has to keep
// waiting instead.
func TestReseedWithoutAKeyframeKeepsTheViewerWaiting(t *testing.T) {
	var opens atomic.Int64
	h := New(Options{
		Logger:            quiet,
		QueueSize:         4,
		GOPMaxBytes:       1, // rejects every frame, including keyframes
		StallAfter:        time.Minute,
		KeyframeAfter:     time.Hour, // the recording path is not what is under test
		ViewerReseedAfter: 30 * time.Millisecond,
	})
	h.Register("cam", func() (Upstream, error) {
		opens.Add(1)
		// No keyframes at all: a camera that only sends an IDR when a session
		// opens looks exactly like this to a viewer that joined later.
		return newFake(nil, 0, 2*time.Millisecond), nil
	})
	t.Cleanup(h.Close)

	rec, err := h.Subscribe("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	view, err := h.SubscribeViewer("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()

	// Feed the recorder, let the viewer rot in its small queue.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-rec.Events():
			}
		}
	}()

	waitFor(t, "the viewer to fall behind", func() bool { return view.behindSince.Load() != 0 }, 3*time.Second)

	// Ask the hub to reseed directly: through the normal path the flag is set
	// again by the very next overflow, so an end-to-end assertion cannot tell a
	// successful reseed from a failed one.
	h.mu.Lock()
	src := h.sources["cam"]
	h.mu.Unlock()
	if src == nil {
		t.Fatal("no source registered")
	}
	reseeded, _, _ := src.reseedStalledViewers(time.Nanosecond)
	if reseeded != 0 {
		t.Fatalf("reseeded = %d with an empty cache: a viewer cannot be recovered from frames it never got", reseeded)
	}
	if view.behindSince.Load() == 0 {
		t.Fatal("the viewer was marked recovered although no keyframe was ever delivered")
	}
	var st Stats
	for _, s := range h.Stats() {
		if s.ID == "cam" {
			st = s
		}
	}
	if st.ViewersStalled != 1 {
		t.Fatalf("viewers_stalled = %d, want 1: a viewer waiting for a keyframe must be visible", st.ViewersStalled)
	}
	if st.ViewerWaitMS <= 0 {
		t.Fatalf("viewer_wait_ms = %d, want the wait to be measured", st.ViewerWaitMS)
	}
}

// The positive half: when the cache does hold a keyframe, the first thing the
// viewer receives after a reseed is that keyframe, not a middle frame.
func TestReseedStartsWithAKeyframe(t *testing.T) {
	var opens atomic.Int64
	h := New(Options{
		Logger:            quiet,
		QueueSize:         2,
		GOPMaxBytes:       1 << 20,
		StallAfter:        time.Minute,
		KeyframeAfter:     time.Hour,
		ViewerReseedAfter: 30 * time.Millisecond,
	})
	h.Register("cam", func() (Upstream, error) {
		opens.Add(1)
		return newFake(nil, 4, 2*time.Millisecond), nil
	})
	t.Cleanup(h.Close)

	rec, err := h.Subscribe("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	view, err := h.SubscribeViewer("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-rec.Events():
			}
		}
	}()

	// Drop everything the viewer was given while it was healthy, so the first
	// event we look at after the reseed is one the hub replayed.
	waitFor(t, "the viewer to fall behind", func() bool { return view.behindSince.Load() != 0 }, 3*time.Second)
	drain(view)

	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-view.Events():
			if ev.Reset {
				continue
			}
			if !ev.Frame.Keyframe {
				t.Fatalf("first replayed frame was not a keyframe: seq=%d pts=%d",
					ev.Frame.Seq, ev.Frame.PTS)
			}
			if ev.Frame.Codec != media.CodecH265 {
				t.Fatalf("codec = %v, want the cached one", ev.Frame.Codec)
			}
			return
		case <-deadline:
			t.Fatal("no frame arrived after the reseed")
		}
	}
}
