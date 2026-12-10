package hub

import (
	"sync/atomic"
	"testing"
	"time"
)

// A viewer and the recorder consume the same camera session. These tests pin
// down who is allowed to restart it: only the recording path. The failure they
// guard against is a slow phone watching the yard restarting the camera and
// leaving a hole in every recording of it.

func newKindTestHub(t *testing.T, keyEvery int, interval time.Duration) (*Hub, *atomic.Int64) {
	t.Helper()
	opens := &atomic.Int64{}
	h := New(Options{
		Logger:        quiet,
		QueueSize:     2, // small on purpose: it is the congestion we want
		GOPMaxBytes:   1 << 20,
		StallAfter:    5 * time.Second,
		KeyframeAfter: 120 * time.Millisecond,
	})
	h.Register("cam", func() (Upstream, error) {
		opens.Add(1)
		return newFake(nil, keyEvery, interval), nil
	})
	t.Cleanup(h.Close)
	return h, opens
}

func TestViewerStarvationNeverRestartsTheCamera(t *testing.T) {
	h, opens := newKindTestHub(t, 0, 2*time.Millisecond) // no keyframes at all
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

	// Keep the recorder fed; let the viewer rot.
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-rec.Events():
			}
		}
	}()
	defer close(stop)

	waitFor(t, "the viewer to fall behind", func() bool { return view.behindSince.Load() != 0 }, 3*time.Second)
	// The watchdog runs on a one-second tick, so a shorter wait would pass even
	// with the bug present. 1.5 s guarantees at least one tick saw the stall.
	time.Sleep(1500 * time.Millisecond)

	if n := opens.Load(); n != 1 {
		t.Fatalf("upstream opened %d times, want 1: a viewer must not restart the camera", n)
	}
	var st Stats
	for _, s := range h.Stats() {
		if s.ID == "cam" {
			st = s
		}
	}
	if st.ViewersStalled != 1 {
		t.Fatalf("viewers_stalled = %d, want 1 (the stall must stay visible)", st.ViewersStalled)
	}
	if st.Reconnects != 0 {
		t.Fatalf("reconnects = %d, want 0", st.Reconnects)
	}
	if st.RecordSubs != 1 || st.Viewers != 1 {
		t.Fatalf("record_subs = %d viewers = %d, want 1/1", st.RecordSubs, st.Viewers)
	}
}

func TestRecordingStarvationStillRestartsTheCamera(t *testing.T) {
	h, opens := newKindTestHub(t, 0, 2*time.Millisecond)
	rec, err := h.Subscribe("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	// Never read: the recorder's queue fills, it drops mid-GOP, and with no
	// keyframe coming it can never catch up. This is the 38-minute stall.

	waitFor(t, "the recorder to be restarted", func() bool { return opens.Load() >= 2 }, 3*time.Second)
}

func TestViewerStallLeavesTheRecorderRecording(t *testing.T) {
	h, _ := newKindTestHub(t, 0, 2*time.Millisecond)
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

	var got atomic.Int64
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-rec.Events():
				got.Add(1)
			}
		}
	}()
	defer close(stop)

	waitFor(t, "the viewer to fall behind", func() bool { return view.behindSince.Load() != 0 }, 3*time.Second)
	before := got.Load()
	time.Sleep(300 * time.Millisecond)
	if got.Load() <= before {
		t.Fatalf("recorder received %d frames after the viewer stalled, want more", got.Load()-before)
	}
}

func TestKeyframeReleasesAStalledConsumer(t *testing.T) {
	// Every 8th frame is a keyframe, so the stall ends by itself.
	h, opens := newKindTestHub(t, 8, 2*time.Millisecond)
	rec, err := h.Subscribe("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	waitFor(t, "the recorder to fall behind", func() bool { return rec.behindSince.Load() != 0 }, 3*time.Second)

	// Now consume: the next keyframe must reach the consumer and end the wait.
	// behindSince is not asserted afterwards: with a 2-frame queue the very next
	// mid-GOP drop sets it again, which is the mechanism working, not a bug. The
	// claim under test is that a keyframe ends the starvation instead of the
	// session being restarted.
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev, ok := <-rec.Events():
			if !ok {
				continue
			}
			if ev.Reset || ev.Frame.Keyframe {
				if n := opens.Load(); n != 1 {
					t.Fatalf("upstream reopened %d times; the keyframe arrived in time", n)
				}
				return
			}
		case <-deadline:
			t.Fatalf("no keyframe reached the consumer")
		}
	}
}

func TestClosedConsumerIsForgotten(t *testing.T) {
	h, opens := newKindTestHub(t, 0, 2*time.Millisecond)
	rec, err := h.Subscribe("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	view, err := h.SubscribeViewer("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the viewer to fall behind", func() bool { return view.behindSince.Load() != 0 }, 3*time.Second)
	view.Close()

	var st Stats
	for _, s := range h.Stats() {
		if s.ID == "cam" {
			st = s
		}
	}
	if st.Viewers != 0 || st.ViewersStalled != 0 {
		t.Fatalf("viewers = %d stalled = %d after Close, want 0/0", st.Viewers, st.ViewersStalled)
	}
	if n := opens.Load(); n != 1 {
		t.Fatalf("upstream opened %d times, want 1", n)
	}
}

func TestSubscribeDefaultsToRecordingKind(t *testing.T) {
	h, _ := newKindTestHub(t, 0, time.Hour)
	rec, err := h.Subscribe("cam")
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	view, err := h.SubscribeViewer("cam")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	if rec.Kind() != KindRecord {
		t.Fatalf("Subscribe kind = %q, want %q: the default must keep the keyframe watchdog", rec.Kind(), KindRecord)
	}
	if view.Kind() != KindViewer {
		t.Fatalf("SubscribeViewer kind = %q, want %q", view.Kind(), KindViewer)
	}
}

func TestRepeatedViewerCongestionDoesNotReopenTheCamera(t *testing.T) {
	h, opens := newKindTestHub(t, 0, 2*time.Millisecond)
	rec, err := h.Subscribe("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	go func() {
		for range rec.Events() {
		}
	}()

	// Three viewers come and go, each one stalling first. A live view that
	// reconnects is normal; the camera must not be dragged into it.
	for i := 0; i < 3; i++ {
		view, err := h.SubscribeViewer("cam", "cam#0")
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "viewer to fall behind", func() bool { return view.behindSince.Load() != 0 }, 3*time.Second)
		view.Close()
	}
	if n := opens.Load(); n != 1 {
		t.Fatalf("upstream opened %d times, want 1", n)
	}
}

func TestHubCloseDetachesEveryConsumer(t *testing.T) {
	// The shutdown path is Close(), not context cancellation: cancelling the
	// option context only stops the dial loop, leaving subscribers attached
	// until Close runs (runtime.stop() does exactly that).
	h, _ := newKindTestHub(t, 5, 2*time.Millisecond)
	rec, err := h.Subscribe("cam")
	if err != nil {
		t.Fatal(err)
	}
	view, err := h.SubscribeViewer("cam")
	if err != nil {
		t.Fatal(err)
	}
	h.Close()
	for name, sub := range map[string]*Subscriber{"record": rec, "viewer": view} {
		select {
		case <-sub.Done():
		case <-time.After(3 * time.Second):
			t.Fatalf("%s subscriber stayed alive after Hub.Close", name)
		}
	}
}
