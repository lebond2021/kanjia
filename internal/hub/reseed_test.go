package hub

import (
	"testing"
	"time"

	"kanjia/internal/media"
)

// A viewer that dropped a frame cannot follow the rest of the GOP and, on a
// camera that only sends an IDR when a session opens, would wait forever. It
// may not restart the camera (that would cost a recording gap), so the hub
// replays the cached GOP into its queue instead.
func TestAStalledViewerIsReseededFromTheCachedGOP(t *testing.T) {
	h := New(Options{Logger: quiet, QueueSize: 8})
	t.Cleanup(h.Close)

	s := &source{id: "cam", hub: h, gops: map[string]*gopState{}, subs: map[*Subscriber]struct{}{}}
	sub := &Subscriber{
		src: s, ch: make(chan Event, 8), done: make(chan struct{}),
		kind: KindViewer, allow: map[string]bool{"cam#1": true},
	}
	s.subs[sub] = struct{}{}
	s.gops["cam#1"] = &gopState{frames: []media.Frame{
		{Codec: media.CodecH265, Keyframe: true, Seq: 1, Lens: "cam#1"},
		{Codec: media.CodecH265, Seq: 2, Lens: "cam#1"},
	}}
	sub.behind.Store(true)
	sub.behindSince.Store(time.Now().Add(-5 * time.Second).UnixNano())

	reseeded, dropped, _ := s.reseedStalledViewers(time.Second)
	if reseeded != 1 || dropped != 0 {
		t.Fatalf("reseeded=%d dropped=%d, want 1 and 0", reseeded, dropped)
	}
	if sub.behind.Load() {
		t.Fatal("the viewer is still marked behind after a successful reseed")
	}
	ev, ok := <-sub.Events()
	if !ok {
		t.Fatal("the subscriber was closed instead of reseeded")
	}
	if !ev.Frame.Keyframe || ev.Frame.Seq != 1 {
		t.Fatalf("first replayed frame seq=%d keyframe=%v, want the cached keyframe",
			ev.Frame.Seq, ev.Frame.Keyframe)
	}
}

// The reseed must not fire early: a viewer that dropped one frame and is
// already keeping up again should not be rewound for no reason.
func TestTheReseedWaitsForItsDelay(t *testing.T) {
	h := New(Options{Logger: quiet, QueueSize: 8})
	t.Cleanup(h.Close)

	s := &source{id: "cam", hub: h, gops: map[string]*gopState{}, subs: map[*Subscriber]struct{}{}}
	sub := &Subscriber{
		src: s, ch: make(chan Event, 8), done: make(chan struct{}),
		kind: KindViewer, allow: map[string]bool{"cam#1": true},
	}
	s.subs[sub] = struct{}{}
	s.gops["cam#1"] = &gopState{frames: []media.Frame{
		{Codec: media.CodecH265, Keyframe: true, Seq: 1, Lens: "cam#1"},
	}}
	sub.behind.Store(true)
	sub.behindSince.Store(time.Now().UnixNano())

	if reseeded, dropped, _ := s.reseedStalledViewers(2 * time.Second); reseeded != 0 || dropped != 0 {
		t.Fatalf("reseeded=%d dropped=%d before the delay elapsed", reseeded, dropped)
	}
	if !sub.behind.Load() {
		t.Fatal("the viewer was released before the delay elapsed")
	}
}

// A recording consumer that falls behind still gets the reconnect path: the
// reseed is for viewers only, because a recorder needs an unbroken GOP.
func TestTheReseedIgnoresRecordingConsumers(t *testing.T) {
	h := New(Options{Logger: quiet, QueueSize: 8})
	t.Cleanup(h.Close)

	s := &source{id: "cam", hub: h, gops: map[string]*gopState{}, subs: map[*Subscriber]struct{}{}}
	sub := &Subscriber{
		src: s, ch: make(chan Event, 8), done: make(chan struct{}),
		kind: KindRecord, allow: map[string]bool{"cam#1": true},
	}
	s.subs[sub] = struct{}{}
	s.gops["cam#1"] = &gopState{frames: []media.Frame{
		{Codec: media.CodecH265, Keyframe: true, Seq: 1, Lens: "cam#1"},
	}}
	sub.behind.Store(true)
	sub.behindSince.Store(time.Now().Add(-time.Minute).UnixNano())

	if reseeded, dropped, _ := s.reseedStalledViewers(time.Second); reseeded != 0 || dropped != 0 {
		t.Fatalf("reseeded=%d dropped=%d for a recording consumer", reseeded, dropped)
	}
	if !sub.behind.Load() {
		t.Fatal("a recording consumer was released by the viewer path")
	}
}
