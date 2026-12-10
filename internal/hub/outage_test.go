package hub

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// The production incident of 2026-12-10 looked like a 74 s outage in the logs
// and a 221 s hole in the recording. Both numbers were real; they measured
// different things. A session that opens and delivers no frame overwrote the
// "last frame" timestamp with its own start, so the next generation measured
// from there. This test pins the two measurements apart.
func TestOutageCoversEveryAttemptThatDeliveredNothing(t *testing.T) {
	var opens atomic.Int64
	h := New(Options{
		Logger:     quiet,
		QueueSize:  64,
		StallAfter: time.Minute,
		Backoff:    []time.Duration{5 * time.Millisecond},
		BackoffCap: 5 * time.Millisecond,
	})
	h.Register("cam", func() (Upstream, error) {
		switch n := opens.Add(1); {
		case n == 1:
			// A short healthy session: it is the source of the last real frame.
			return &fakeUpstream{keyEvery: 1, interval: 2 * time.Millisecond, failAfter: 3}, nil
		case n <= 3:
			// Two sessions that connect and produce nothing at all.
			return &fakeUpstream{silentFor: 30 * time.Millisecond}, nil
		default:
			return newFake(nil, 1, 5*time.Millisecond), nil
		}
	})
	t.Cleanup(h.Close)

	sub, err := h.Subscribe("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-sub.Events():
			}
		}
	}()

	waitFor(t, "the recovering generation to deliver a frame", func() bool {
		for _, s := range h.Stats() {
			if s.ID == "cam" {
				return s.OutageMS > 0
			}
		}
		return false
	}, 5*time.Second)

	var st Stats
	for _, s := range h.Stats() {
		if s.ID == "cam" {
			st = s
		}
	}
	if st.Reconnects < 2 {
		t.Fatalf("reconnects = %d, want at least 2: the silent sessions should each count", st.Reconnects)
	}
	// The chain covers both silent sessions, the last hop only the second one.
	if st.OutageMS < 30 {
		t.Fatalf("outage_ms = %d, want the whole chain (both silent sessions)", st.OutageMS)
	}
	if st.DownMS >= st.OutageMS {
		t.Fatalf("down_ms = %d should be shorter than outage_ms = %d: "+
			"down_ms is the last hop only", st.DownMS, st.OutageMS)
	}
	// The chain has to be measurably longer than the last hop, otherwise the
	// two fields are the same number under a different name.
	if st.OutageMS-st.DownMS < 15 {
		t.Fatalf("outage_ms = %d is only %d ms longer than down_ms = %d: "+
			"the first silent session was not counted",
			st.OutageMS, st.OutageMS-st.DownMS, st.DownMS)
	}
}

// A dial that never succeeds must not shorten the chain either: the outage
// starts at the last frame a consumer actually saw.
func TestOutageStartsAtTheLastRealFrame(t *testing.T) {
	var opens atomic.Int64
	h := New(Options{
		Logger:     quiet,
		QueueSize:  64,
		StallAfter: time.Minute,
		Backoff:    []time.Duration{5 * time.Millisecond},
		BackoffCap: 5 * time.Millisecond,
	})
	h.Register("cam", func() (Upstream, error) {
		n := opens.Add(1)
		if n >= 2 && n <= 4 {
			return nil, errors.New("dial: no route to host")
		}
		if n == 1 {
			return &fakeUpstream{keyEvery: 1, interval: 2 * time.Millisecond, failAfter: 3}, nil
		}
		return newFake(nil, 1, 5*time.Millisecond), nil
	})
	t.Cleanup(h.Close)

	sub, err := h.Subscribe("cam", "cam#0")
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-sub.Events():
			}
		}
	}()

	waitFor(t, "the session to come back after three failed dials", func() bool {
		for _, s := range h.Stats() {
			if s.ID == "cam" {
				return s.Frames > 5 && s.OutageMS > 0
			}
		}
		return false
	}, 5*time.Second)

	var st Stats
	for _, s := range h.Stats() {
		if s.ID == "cam" {
			st = s
		}
	}
	if st.OutageMS < 10 {
		t.Fatalf("outage_ms = %d, want the failed dials counted", st.OutageMS)
	}
	// A generation is a session, not an attempt: three dials that never
	// connected must not look like three sessions in the history.
	if st.Generation != 2 {
		t.Fatalf("generation = %d, want 2 sessions (the first and the recovery)", st.Generation)
	}
}
