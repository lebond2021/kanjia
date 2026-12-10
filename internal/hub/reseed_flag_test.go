package hub

import (
	"sync/atomic"
	"testing"
	"time"
)

// A viewer that feeds a running decoder must never be rewound. The hub's cached
// GOP replay restarts the stream in the past, and ffmpeg answers that with
// "Duplicate POC in a sequence" plus "Could not find ref" instead of recovering
// (measured on a 10 s open GOP in the lab). Such a viewer waits for the next
// keyframe and the player reconnects; the recording path is unaffected either
// way because it never subscribes as a viewer.
func TestNoReseedViewerIsNotRewound(t *testing.T) {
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
	view, err := h.SubscribeViewerNoReseed("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()

	// Keep the recorder draining so only the viewer falls behind.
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

	h.mu.Lock()
	src := h.sources["cam"]
	h.mu.Unlock()
	if src == nil {
		t.Fatal("no source registered")
	}

	before := len(view.ch)
	if reseeded, _, _ := src.reseedStalledViewers(time.Nanosecond); reseeded != 0 {
		t.Fatalf("reseeded = %d, want 0: a decoder that is already running cannot be rewound", reseeded)
	}
	if after := len(view.ch); after > before {
		t.Fatalf("queued frames %d -> %d: the cache was replayed into a no-reseed viewer", before, after)
	}
	if view.behindSince.Load() == 0 {
		t.Fatal("the viewer was marked recovered although nothing was replayed")
	}
}

// The control: a plain viewer (a browser that can restart its own decoder) is
// still recovered from the cache.
func TestReseedViewerIsStillRewound(t *testing.T) {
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

	waitFor(t, "the viewer to fall behind", func() bool { return view.behindSince.Load() != 0 }, 3*time.Second)

	// Let the pump do the reseed through its normal timer, and drop whatever the
	// viewer held from before, so the next frame can only be a replay.
	drain(view)
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-view.Events():
			if ev.Reset {
				continue
			}
			if !ev.Frame.Keyframe {
				t.Fatalf("first replayed frame was not a keyframe: seq=%d", ev.Frame.Seq)
			}
			return
		case <-deadline:
			t.Fatal("a plain viewer was not recovered from the cached GOP")
		}
	}
}
