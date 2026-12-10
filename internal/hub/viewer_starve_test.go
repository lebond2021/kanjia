package hub

import (
	"errors"
	"testing"
	"time"

	"kanjia/internal/media"
)

// A viewer that dropped a frame can only be given the next keyframe. On a
// MISS/CS2 camera that sends one IDR per session, "next keyframe" can mean
// "never", and before this bound the hub left the consumer waiting with no
// frames, no error and an HTTP response that stayed open: a black screen that
// looks exactly like a broken camera.
//
// These tests pin the two halves of the decision: a viewer past the bound is
// closed with ErrViewerStarved so every client sees EOF and reconnects, and a
// viewer inside the bound, or a recording consumer, is left alone.

func stalledViewer(h *Hub, behind time.Duration, aes ...bool) (*source, *Subscriber) {
	noReseed := len(aes) > 0 && aes[0]
	s := &source{id: "cam", hub: h, gops: map[string]*gopState{}, subs: map[*Subscriber]struct{}{}}
	sub := &Subscriber{
		src: s, ch: make(chan Event, 8), done: make(chan struct{}),
		kind: KindViewer, noReseed: noReseed, allow: map[string]bool{"cam#1": true},
	}
	s.subs[sub] = struct{}{}
	s.gops["cam#1"] = &gopState{frames: []media.Frame{
		{Codec: media.CodecH265, Keyframe: true, Seq: 1, Lens: "cam#1"},
	}}
	sub.behind.Store(true)
	sub.behindSince.Store(time.Now().Add(-behind).UnixNano())
	return s, sub
}

func TestAViewerPastTheBoundIsClosedWithAReason(t *testing.T) {
	h := New(Options{Logger: quiet, QueueSize: 8, ViewerKeyframeWait: 15 * time.Second})
	t.Cleanup(h.Close)
	s, sub := stalledViewer(h, time.Minute, true)

	// after = time.Hour keeps the reseed out of the way, so the only path that
	// can act on this viewer is the new bound.
	reseeded, dropped, expired := s.reseedStalledViewers(time.Hour)
	if reseeded != 0 || dropped != 0 || expired != 1 {
		t.Fatalf("reseeded=%d dropped=%d expired=%d, want 0/0/1", reseeded, dropped, expired)
	}
	select {
	case <-sub.Done():
	default:
		t.Fatal("the viewer was not closed: the client is left with an open response and no picture")
	}
	if err := sub.Err(); !errors.Is(err, ErrViewerStarved) {
		t.Fatalf("Err() = %v, want ErrViewerStarved so the session can tell starved from client-closed", err)
	}
	if n := s.starved.Load(); n != 1 {
		t.Fatalf("starved counter = %d, want 1", n)
	}
}

func TestAViewerInsideTheBoundKeepsWaiting(t *testing.T) {
	h := New(Options{Logger: quiet, QueueSize: 8, ViewerKeyframeWait: time.Hour})
	t.Cleanup(h.Close)
	s, sub := stalledViewer(h, time.Minute, true)

	if _, _, expired := s.reseedStalledViewers(0); expired != 0 {
		t.Fatalf("expired=%d before the bound elapsed", expired)
	}
	select {
	case <-sub.Done():
		t.Fatal("the viewer was closed before the keyframe wait elapsed")
	default:
	}
	if !sub.behind.Load() {
		t.Fatal("the viewer is no longer marked behind: viewers_stalled would lie")
	}
}

// The bound must not touch the recording path: a record consumer that is starved
// is the job of the keyframe watchdog, which may restart the camera.
func TestTheBoundIgnoresRecordingConsumers(t *testing.T) {
	h := New(Options{Logger: quiet, QueueSize: 8, ViewerKeyframeWait: time.Millisecond})
	t.Cleanup(h.Close)
	s := &source{id: "cam", hub: h, gops: map[string]*gopState{}, subs: map[*Subscriber]struct{}{}}
	sub := &Subscriber{
		src: s, ch: make(chan Event, 8), done: make(chan struct{}),
		kind: KindRecord, allow: map[string]bool{"cam#1": true},
	}
	s.subs[sub] = struct{}{}
	sub.behind.Store(true)
	sub.behindSince.Store(time.Now().Add(-time.Hour).UnixNano())

	if _, _, expired := s.reseedStalledViewers(0); expired != 0 {
		t.Fatalf("expired=%d for a recording consumer", expired)
	}
	select {
	case <-sub.Done():
		t.Fatal("a recording consumer was closed by the viewer bound")
	default:
	}
}

// End to end through the pump: a camera that never sends a keyframe must not
// leave a viewer hanging until the session dies on its own.
func TestThePumpClosesAViewerTheCameraNeverFeeds(t *testing.T) {
	h := New(Options{
		Logger: quiet, QueueSize: 2, GOPMaxBytes: 1 << 20,
		StallAfter: time.Minute, KeyframeAfter: time.Minute,
		ViewerKeyframeWait: 100 * time.Millisecond,
	})
	h.Register("cam", func() (Upstream, error) { return newFake(nil, 0, 5*time.Millisecond), nil })
	t.Cleanup(h.Close)

	rec, err := h.Subscribe("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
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

	view, err := h.SubscribeViewerNoReseed("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()

	select {
	case <-view.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the viewer was never closed; a camera without keyframes still leaves a black screen")
	}
	if err := view.Err(); !errors.Is(err, ErrViewerStarved) {
		t.Fatalf("Err() = %v, want ErrViewerStarved", err)
	}
	var st Stats
	for _, s := range h.Stats() {
		if s.ID == "cam" {
			st = s
		}
	}
	if st.ViewersExpired != 1 {
		t.Fatalf("viewers_expired = %d, want 1", st.ViewersExpired)
	}
}
