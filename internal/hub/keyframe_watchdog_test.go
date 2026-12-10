package hub

import (
	"sync/atomic"
	"testing"
	"time"

	"kanjia/internal/media"
)

// A consumer that drops one frame mid-GOP can only be given a clean start at
// the next keyframe. Mi cameras send one when a session opens and not
// afterwards, so a recorder that fell behind waited forever: frames kept
// arriving, the stall watchdog saw a healthy stream, and no segment was
// written until the process restarted. The wait has to be bounded here.
func TestStarvedConsumerForcesAReconnect(t *testing.T) {
	var opens atomic.Int64
	h := New(Options{
		Logger:        quiet,
		QueueSize:     1,
		KeyframeAfter: 200 * time.Millisecond,
		StallAfter:    5 * time.Second,
		// Fail fast: the test only needs to see a second dial.
		Backoff:    []time.Duration{10 * time.Millisecond},
		BackoffCap: 20 * time.Millisecond,
	})
	h.Register("cam", func() (Upstream, error) {
		opens.Add(1)
		// keyEvery 0: never a keyframe, which is what a running Mi session
		// looks like to a consumer that has fallen behind.
		return &fakeUpstream{interval: 5 * time.Millisecond}, nil
	})
	defer h.Close()

	sub, err := h.Subscribe("cam")
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()

	// Never read: the one-slot buffer fills and the next inter-frame is
	// dropped, which is exactly how the recorder gets marked behind.
	waitFor(t, "the consumer to fall behind", func() bool { return sub.Drops() > 0 }, 2*time.Second)
	waitFor(t, "the upstream to be restarted", func() bool { return opens.Load() >= 2 }, 5*time.Second)
}

// The clock must be cleared by the keyframe that ends the wait, otherwise a
// camera with a normal GOP would be reconnected once it had ever dropped a
// frame.
func TestKeyframeEndsTheWait(t *testing.T) {
	sub := &Subscriber{ch: make(chan Event, 1), done: make(chan struct{})}

	sub.offer(Event{Frame: media.Frame{Data: []byte{1}}}) // fills the buffer
	sub.offer(Event{Frame: media.Frame{Data: []byte{2}}}) // dropped mid-GOP
	if sub.behindSince.Load() == 0 {
		t.Fatal("a drop mid-GOP must start the keyframe clock")
	}
	first := sub.behindSince.Load()

	// Another drop must not push the deadline forward.
	sub.offer(Event{Frame: media.Frame{Data: []byte{3}}})
	if got := sub.behindSince.Load(); got != first {
		t.Fatalf("behindSince moved on a second drop: %d -> %d", first, got)
	}

	sub.drain()
	sub.offer(Event{Frame: media.Frame{Keyframe: true}})
	if got := sub.behindSince.Load(); got != 0 {
		t.Fatalf("behindSince = %d after a keyframe, want 0", got)
	}
	if sub.behind.Load() {
		t.Fatal("the keyframe did not clear the behind flag")
	}
}
