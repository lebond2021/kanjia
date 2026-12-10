package hub

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"kanjia/internal/media"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// fakeUpstream emits a frame every interval, marking every keyEvery-th one as a
// keyframe. failAfter > 0 ends the session with an error after that many frames;
// block makes it emit nothing at all (used for the stall watchdog).
type fakeUpstream struct {
	opens     *atomic.Int64
	keyEvery  int
	interval  time.Duration
	failAfter int
	block     bool
	lens      string
	// silentFor makes the session open successfully and then deliver nothing
	// before failing. That is the shape of the production incident: the dial
	// worked, so the connection looked healthy, but no media ever arrived.
	silentFor time.Duration
}

func (f *fakeUpstream) Run(ctx context.Context, emit func(media.Frame)) error {
	if f.silentFor > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(f.silentFor):
			return errors.New("no media")
		}
	}
	lens := f.lens
	if lens == "" {
		lens = "cam#0"
	}
	for i := 0; ; i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if f.block {
			<-ctx.Done()
			return ctx.Err()
		}
		if f.failAfter > 0 && i >= f.failAfter {
			return errors.New("upstream boom")
		}
		key := f.keyEvery > 0 && i%f.keyEvery == 0
		emit(media.Frame{
			Codec:    media.CodecH265,
			Keyframe: key,
			PTS:      int64(i) * 1000,
			Seq:      uint32(i),
			Lens:     lens,
			Data:     []byte{byte(i), 0x01, 0x02},
		})
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(f.interval):
		}
	}
}

func (f *fakeUpstream) Close() error { return nil }

func newFake(opens *atomic.Int64, keyEvery int, interval time.Duration) *fakeUpstream {
	return &fakeUpstream{opens: opens, keyEvery: keyEvery, interval: interval}
}

func waitFor(t *testing.T, what string, cond func() bool, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

// drain counts queued events without blocking.
func drain(s *Subscriber) int {
	n := 0
	for {
		select {
		case <-s.Events():
			n++
		default:
			return n
		}
	}
}

func TestSingleUpstreamSharedBySubscribers(t *testing.T) {
	var opens atomic.Int64
	h := New(Options{Logger: quiet, QueueSize: 64})
	h.Register("cam", func() (Upstream, error) {
		opens.Add(1)
		return newFake(&opens, 5, 2*time.Millisecond), nil
	})
	defer h.Close()

	a, err := h.Subscribe("cam")
	if err != nil {
		t.Fatal(err)
	}
	b, err := h.Subscribe("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}

	waitFor(t, "frames on both subscribers", func() bool {
		return drain(a)+drain(b) > 4
	}, time.Second)

	if got := opens.Load(); got != 1 {
		t.Fatalf("upstream opened %d times, want 1", got)
	}
	a.Close()
	b.Close()

	waitFor(t, "upstream released", func() bool {
		st := h.Stats()
		return len(st) == 1 && st[0].Subs == 0 && !st[0].Running
	}, time.Second)
}

func TestGOPReplayStartsWithKeyframe(t *testing.T) {
	var opens atomic.Int64
	h := New(Options{Logger: quiet, QueueSize: 128})
	h.Register("cam", func() (Upstream, error) {
		opens.Add(1)
		return &fakeUpstream{block: true}, nil
	})
	defer h.Close()

	first, err := h.Subscribe("cam")
	if err != nil {
		t.Fatal(err)
	}
	src := h.sources["cam"]
	// Subscribe only spawns the session goroutine; that goroutine resets the
	// GOP ring as its first act. Dispatching before it runs means the frames go
	// into a ring that is about to be replaced, and the subscriber then gets the
	// reset event instead of the replay. Wait for the first reset so the ring we
	// fill is the one the replay reads.
	waitFor(t, "session start", func() bool { return src.resets.Load() > 0 }, 5*time.Second)
	src.mu.Lock()
	src.gen = 1
	src.mu.Unlock()
	src.dispatch(media.Frame{Keyframe: true, Lens: "cam#0", Data: []byte{1}})
	src.dispatch(media.Frame{Lens: "cam#0", Data: []byte{2}})
	src.dispatch(media.Frame{Keyframe: true, Lens: "cam#1", Data: []byte{7}})
	src.dispatch(media.Frame{Lens: "cam#0", Data: []byte{3}})

	second, err := h.Subscribe("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}
	ev, ok := <-second.Events()
	if !ok {
		t.Fatal("no replay event")
	}
	if !ev.Frame.Keyframe || ev.Frame.Lens != "cam#0" {
		t.Fatalf("replay head = %+v, want keyframe of cam#0", ev.Frame)
	}
	if len(ev.Frame.Data) != 1 || ev.Frame.Data[0] != 1 {
		t.Fatalf("replay did not start at the GOP head: %v", ev.Frame.Data)
	}
	// The replay carries the two remaining frames of cam#0. Read exactly those:
	// anything more would depend on a later session event, which only arrives
	// when the stall watchdog fires ten seconds from now.
	for i := 0; i < 2; i++ {
		select {
		case ev = <-second.Events():
			if ev.Frame.Lens == "cam#1" {
				t.Fatal("lens filter not applied to replay")
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("replay delivered %d frames, want 3", i+1)
		}
	}
	first.Close()
	second.Close()
}

func TestKeyframeClearsGOPPerLens(t *testing.T) {
	h := New(Options{Logger: quiet, GOPMaxBytes: 8})
	defer h.Close()
	h.Register("cam", func() (Upstream, error) { return nil, errors.New("not used") })

	src := &source{id: "cam", hub: h, subs: make(map[*Subscriber]struct{}), gops: make(map[string]*gopState)}
	h.sources["cam"] = src

	src.dispatch(media.Frame{Keyframe: true, Lens: "a", Data: []byte{1, 2, 3}})
	src.dispatch(media.Frame{Lens: "a", Data: []byte{4, 5}})
	src.dispatch(media.Frame{Keyframe: true, Lens: "b", Data: []byte{9}})
	if got := src.gops["a"].bytes; got != 5 {
		t.Fatalf("lens a bytes = %d, want 5", got)
	}
	src.dispatch(media.Frame{Keyframe: true, Lens: "a", Data: []byte{7, 7, 7, 7}})
	if len(src.gops["a"].frames) != 1 || src.gops["a"].bytes != 4 {
		t.Fatalf("GOP a not reset on keyframe: %d frames, %d bytes",
			len(src.gops["a"].frames), src.gops["a"].bytes)
	}
	if len(src.gops["b"].frames) != 1 {
		t.Fatal("keyframe on lens a cleared lens b")
	}
	// A frame larger than the ceiling is not cached but must not corrupt state.
	src.dispatch(media.Frame{Lens: "a", Data: make([]byte, 32)})
	if len(src.gops["a"].frames) != 1 {
		t.Fatalf("oversized frame cached: %d", len(src.gops["a"].frames))
	}
}

func TestSlowSubscriberDrops(t *testing.T) {
	h := New(Options{Logger: quiet, QueueSize: 4})
	defer h.Close()
	h.Register("cam", func() (Upstream, error) { return nil, errors.New("not used") })

	src := &source{id: "cam", hub: h, subs: make(map[*Subscriber]struct{}), gops: make(map[string]*gopState)}
	h.sources["cam"] = src

	slow := &Subscriber{src: src, ch: make(chan Event, 4), done: make(chan struct{})}
	src.subs[slow] = struct{}{}
	for i := 0; i < 50; i++ {
		src.dispatch(media.Frame{Lens: "cam#0", Data: []byte{byte(i)}})
	}
	if slow.Drops() != 46 {
		t.Fatalf("drops = %d, want 46", slow.Drops())
	}
	if src.drops.Load() != 46 {
		t.Fatalf("source drops = %d, want 46", src.drops.Load())
	}
}

func TestResetEventOnReconnect(t *testing.T) {
	var opens atomic.Int64
	h := New(Options{Logger: quiet, QueueSize: 64, Backoff: []time.Duration{time.Millisecond}})
	h.Register("cam", func() (Upstream, error) {
		opens.Add(1)
		return &fakeUpstream{keyEvery: 1000, interval: time.Millisecond, failAfter: 3}, nil
	})
	defer h.Close()

	sub, err := h.Subscribe("cam")
	if err != nil {
		t.Fatal(err)
	}
	drainUntil(t, sub, 3*time.Second, func(ev Event) bool { return ev.Reset })
	sub.Close()
}

func drainUntil(t *testing.T, s *Subscriber, timeout time.Duration, pred func(Event) bool) {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case ev := <-s.Events():
			if pred(ev) {
				return
			}
		case <-s.Done():
			t.Fatal("subscriber closed before predicate matched")
		case <-deadline:
			t.Fatal("timeout waiting for event")
		}
	}
}

func TestStallWatchdogForcesReconnect(t *testing.T) {
	var opens atomic.Int64
	var mu sync.Mutex
	h := New(Options{Logger: quiet, StallAfter: 60 * time.Millisecond,
		Backoff: []time.Duration{time.Millisecond}})
	h.Register("cam", func() (Upstream, error) {
		mu.Lock()
		defer mu.Unlock()
		opens.Add(1)
		return &fakeUpstream{block: true}, nil
	})
	defer h.Close()

	sub, err := h.Subscribe("cam")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second open after stall", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return opens.Load() >= 2
	}, 3*time.Second)
	sub.Close()
}

func TestSubscribeUnknownCamera(t *testing.T) {
	h := New(Options{Logger: quiet})
	defer h.Close()
	if _, err := h.Subscribe("nope"); err == nil {
		t.Fatal("expected error")
	}
}

func TestUnregisterStopsSubscribers(t *testing.T) {
	var opens atomic.Int64
	h := New(Options{Logger: quiet})
	h.Register("cam", func() (Upstream, error) {
		return newFake(&opens, 10, time.Millisecond), nil
	})
	sub, err := h.Subscribe("cam")
	if err != nil {
		t.Fatal(err)
	}
	h.Unregister("cam")
	select {
	case <-sub.Done():
	case <-time.After(time.Second):
		t.Fatal("subscriber not closed on unregister")
	}
	if err := sub.Err(); err == nil {
		t.Fatal("expected error on closed subscriber")
	}
}
