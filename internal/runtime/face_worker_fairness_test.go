package runtime

import (
	"context"
	"testing"
	"time"

	"kanjia/internal/face"
	"kanjia/internal/store"
)

// The worker yields to a live viewer because recording and viewing outrank
// history. That rule has a failure mode of its own: a camera somebody watches
// all day would never get its history scanned, which is the same "work that
// never runs" bug this whole line of work is about. These tests pin both
// halves — yield while the viewer is there, and stop yielding after the cap.

// viewerTick prepares a runtime whose queue has one due event and whose
// "somebody is watching" answer is controlled by the caller.
func viewerTick(t *testing.T, busy func() bool) (*Runtime, int64, *int32) {
	t.Helper()
	r := newTestRuntime(t)
	r.cfg.Face.Enabled = true
	r.scanTestEngine = func() (*face.Engine, error) { return nil, nil }
	r.scanTestBusy = busy
	ran := new(int32)
	r.scanTestEvent = func(_ context.Context, _ *face.Engine, task store.FaceScanTask) scanOutcome {
		*ran++
		return scanOutcome{frames: 2, faces: 1, stored: 1}
	}
	now := time.Now()
	ev := testPersonEvent(t, r, now.Add(-time.Minute).UnixMilli(), now.UnixMilli())
	if _, err := r.st.EnqueueFaceScanTasks(context.Background(),
		now.Add(-time.Hour).UnixMilli(), "model-a", now.UnixMilli()); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	return r, ev, ran
}

// TestWorkerYieldsToAPersistentViewer: while somebody watches, a tick claims
// nothing and says why.
func TestWorkerYieldsToAPersistentViewer(t *testing.T) {
	r, _, ran := viewerTick(t, func() bool { return true })

	r.faceWorkerTick(context.Background())

	if *ran != 0 {
		t.Fatalf("the worker ran %d events while a viewer was watching, want 0", *ran)
	}
	stats, err := r.st.FaceScanTaskStats(context.Background())
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats[store.FaceScanPending] != 1 {
		t.Fatalf("the event left the queue: %v", stats)
	}
	w := r.FaceWorkerStatus()
	if w.Deferred != 1 {
		t.Fatalf("deferred = %d, want 1 (the yield has to be visible, not silent)", w.Deferred)
	}
}

// TestWorkerResumesWhenTheViewerLeaves: the yield is a pause, not a stop. The
// next tick after the viewer closes the page does the work.
func TestWorkerResumesWhenTheViewerLeaves(t *testing.T) {
	busy := true
	r, _, ran := viewerTick(t, func() bool { return busy })

	r.faceWorkerTick(context.Background())
	if *ran != 0 {
		t.Fatalf("ran while busy")
	}

	busy = false
	r.faceWorkerTick(context.Background())
	if *ran != 1 {
		t.Fatalf("the worker ran %d events after the viewer left, want 1", *ran)
	}
	stats, _ := r.st.FaceScanTaskStats(context.Background())
	if stats[store.FaceScanDone] != 1 {
		t.Fatalf("the event is not done: %v", stats)
	}
}

// TestAPersistentViewerCannotStarveTheQueue: after scanMaxDefer the worker stops
// asking and does the work anyway. Without this a permanently open live page
// would mean the history is never scanned.
func TestAPersistentViewerCannotStarveTheQueue(t *testing.T) {
	r, _, ran := viewerTick(t, func() bool { return true })

	// The viewer has been there longer than the cap. Setting the timestamp is the
	// same state a real ten-minute wait produces, without the ten minutes.
	r.scanStat.mu.Lock()
	r.scanStat.deferredSince = time.Now().Add(-scanMaxDefer - time.Second)
	r.scanStat.deferred++
	r.scanStat.mu.Unlock()

	r.faceWorkerTick(context.Background())

	if *ran != 1 {
		t.Fatalf("the worker ran %d events past the defer cap, want 1", *ran)
	}
	w := r.FaceWorkerStatus()
	if w.Deferring {
		t.Fatalf("the deferral was not cleared after the pass: %+v", w)
	}
}

// TestDeferExpiresOnlyAfterTheCap is the boundary of the rule above: a viewer
// who arrived a minute ago still gets the yield.
func TestDeferExpiresOnlyAfterTheCap(t *testing.T) {
	r := newTestRuntime(t)
	r.scanStat.mu.Lock()
	r.scanStat.deferredSince = time.Now().Add(-time.Minute)
	r.scanStat.mu.Unlock()
	if r.deferExpired() {
		t.Fatalf("a one-minute-old deferral counted as expired (cap is %s)", scanMaxDefer)
	}

	r.scanStat.mu.Lock()
	r.scanStat.deferredSince = time.Now().Add(-scanMaxDefer - time.Second)
	r.scanStat.mu.Unlock()
	if !r.deferExpired() {
		t.Fatalf("a deferral past %s did not expire", scanMaxDefer)
	}
}
