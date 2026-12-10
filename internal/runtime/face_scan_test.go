package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"kanjia/internal/face"
	"kanjia/internal/store"
)

// TestScanBoundsClamps keeps the backfill from becoming an unbounded crawl: the
// handler accepts whatever the caller sends, and one ffmpeg seek per event is
// not cheap.
func TestScanBoundsClamps(t *testing.T) {
	cases := []struct {
		inH, inL    int
		wantH       int
		wantL       int
		description string
	}{
		{0, 0, 24, 40, "defaults"},
		{-5, -5, 24, 40, "negatives fall back to defaults"},
		{6, 12, 6, 12, "explicit values pass through"},
		{24 * 30, 5000, 24 * 14, 200, "upper bounds"},
	}
	for _, c := range cases {
		h, l := scanBounds(c.inH, c.inL)
		if h != c.wantH || l != c.wantL {
			t.Fatalf("%s: scanBounds(%d,%d) = (%d,%d), want (%d,%d)",
				c.description, c.inH, c.inL, h, l, c.wantH, c.wantL)
		}
	}
}

// TestScanBackoff keeps retries spaced out: an immediately retried event hits the
// same broken condition and spends its whole attempt budget in one pass.
//
// attempts is the execution number that just failed, so entry 1 is the wait after
// the first failure. The old table was indexed from the attempt number after the
// claim had already incremented it, which made the 1 h step unreachable.
func TestScanBackoff(t *testing.T) {
	want := map[int]time.Duration{
		0: 2 * time.Minute, // defensive: an attempt number below one
		1: 2 * time.Minute,
		2: 15 * time.Minute,
		3: time.Hour,
		9: time.Hour, // beyond the table: the longest wait wins
	}
	for attempts, d := range want {
		if got := scanBackoffFor(attempts); got != d {
			t.Fatalf("scanBackoffFor(%d) = %v, want %v", attempts, got, d)
		}
	}
}

// TestScanRetryPlan covers the whole lifecycle in one table: four executions, the
// three backoff steps in order, a terminal fourth, and the two rules that
// override the cap.
func TestScanRetryPlan(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name       string
		attempts   int
		out        scanOutcome
		wantRetry  bool
		wantWaitLo time.Duration
		wantWaitHi time.Duration
	}{
		{"first failure waits 2m", 1, scanOutcome{err: errors.New("x")}, true, 2 * time.Minute, 2 * time.Minute},
		{"second failure waits 15m", 2, scanOutcome{err: errors.New("x")}, true, 15 * time.Minute, 15 * time.Minute},
		{"third failure waits 1h", 3, scanOutcome{err: errors.New("x")}, true, time.Hour, time.Hour},
		{"fourth failure is terminal", 4, scanOutcome{err: errors.New("x")}, false, 0, 0},
		{"a corrupt file is terminal on the first try", 1, scanOutcome{err: errors.New("moov atom not found"), permanent: true}, false, 0, 0},
		{"a missing mount is never terminal", 9, scanOutcome{err: errors.New("no such file"), blocked: true}, true, scanBlockedBackoff, scanBlockedBackoff},
	}
	for _, c := range cases {
		retry, next := scanRetryPlan(store.FaceScanTask{EventID: 1, Attempts: c.attempts}, c.out)
		if retry != c.wantRetry {
			t.Fatalf("%s: retry = %v, want %v", c.name, retry, c.wantRetry)
		}
		if !retry {
			if next != 0 {
				t.Fatalf("%s: next = %d, want 0 for a terminal row", c.name, next)
			}
			continue
		}
		got := time.UnixMilli(next).Sub(now)
		if got < c.wantWaitLo-time.Second || got > c.wantWaitHi+time.Second {
			t.Fatalf("%s: waited %v, want %v", c.name, got, c.wantWaitLo)
		}
	}
}

// TestScanFailureClasses is the classification table: seven classes, not a
// substring list. The old code answered "permanent" for a missing file and for a
// missing mount alike, which is how an unmounted volume abandoned every recording
// it was pointed at.
func TestScanFailureClasses(t *testing.T) {
	healthy := scanEnv{RootOK: true}
	cases := []struct {
		name        string
		err         error
		env         scanEnv
		wantReason  string
		wantPerm    bool
		wantBlocked bool
	}{
		{"nil", nil, healthy, "", false, false},
		{"cancelled", context.Canceled, healthy, store.ReasonCancelled, false, false},
		{"event deleted", store.ErrNotFound, healthy, store.ReasonEventDeleted, true, false},
		{"mount missing wins over the file error", os.ErrNotExist, scanEnv{RootOK: false}, store.ReasonMountMissing, false, true},
		{"segment not committed", errors.New("ffmpeg frame: no segment covers 2026-12-09T10:00:00"), healthy, store.ReasonSegmentPending, false, false},
		{"permission", fmt.Errorf("open: %w", os.ErrPermission), healthy, store.ReasonPermission, false, true},
		{"corrupt container", errors.New("Invalid data found when processing input"), healthy, store.ReasonCorrupt, true, false},
		{"truncated mp4", errors.New("moov atom not found"), healthy, store.ReasonCorrupt, true, false},
		// The exact stderr lines ffmpeg 5.1.9 produces, captured from real files:
		// a 320x240 testsrc clip cut in half, an empty file, random bytes, a
		// directory, and a file the process may not read. frameAt keeps only the
		// first line, which is why these are the strings that actually arrive.
		{"real: empty file", errors.New("ffmpeg frame: exit status 1: [mov,mp4,m4a,3gp,3g2,mj2 @ 0x55d0] moov atom not found"), healthy, store.ReasonCorrupt, true, false},
		{"real: cut in half", errors.New("ffmpeg frame: exit status 1: [mov,mp4,m4a,3gp,3g2,mj2 @ 0x55d0] moov atom not found"), healthy, store.ReasonCorrupt, true, false},
		{"real: header damaged", errors.New("ffmpeg frame: exit status 1: [mov,mp4,m4a,3gp,3g2,mj2 @ 0x55d0] error reading header"), healthy, store.ReasonUnknown, false, false},
		{"real: is a directory", errors.New("ffmpeg frame: exit status 1: /data/rec: Is a directory"), healthy, store.ReasonCorrupt, true, false},
		{"real: permission denied", errors.New("ffmpeg frame: exit status 1: /data/rec/1.mp4: Permission denied"), healthy, store.ReasonPermission, false, true},
		{"real: file gone", errors.New("ffmpeg frame: exit status 1: /data/rec/1.mp4: No such file or directory"), healthy, store.ReasonIOTimeout, false, false},
		// A segment the recorder is still appending to produces the same "moov atom
		// not found" as a broken file; frameAt marks it, so the queue waits instead
		// of declaring the recording damaged.
		{"segment still open", fmt.Errorf("ffmpeg frame: %w: [mov,mp4] moov atom not found", errSegmentOpen), healthy, store.ReasonSegmentPending, false, false},
		{"missing file under a healthy mount", os.ErrNotExist, healthy, store.ReasonIOTimeout, false, false},
		{"disk timeout", errors.New("i/o timeout"), healthy, store.ReasonIOTimeout, false, false},
		{"sample point without a frame", errors.New("ffmpeg frame: no picture at 3.20s"), healthy, store.ReasonIOTimeout, false, false},
		{"deadline", context.DeadlineExceeded, healthy, store.ReasonIOTimeout, false, false},
		{"unknown", errors.New("something new"), healthy, store.ReasonUnknown, false, false},
	}
	for _, c := range cases {
		got := classifyScanFailure(c.err, c.env)
		if got.Reason != c.wantReason || got.Permanent != c.wantPerm || got.Blocked != c.wantBlocked {
			t.Fatalf("%s: classify = %+v, want reason=%q permanent=%v blocked=%v",
				c.name, got, c.wantReason, c.wantPerm, c.wantBlocked)
		}
	}
	// The wrapper the old call sites use must agree with the table.
	if scanFailurePermanent(os.ErrNotExist) {
		t.Fatalf("a missing file must not be permanent under a healthy mount")
	}
}

// TestSecondPassIsRejected makes the "one pass at a time" rule testable: a second
// click must not put another decoder against the live recorder.
func TestSecondPassIsRejected(t *testing.T) {
	r := newTestRuntime(t)
	r.cfg.Face.Enabled = true
	r.scanMu.Lock()
	defer r.scanMu.Unlock()

	if _, err := r.ScanNativeFaces(context.Background(), 24, 40); !errors.Is(err, ErrFaceScanBusy) {
		t.Fatalf("err = %v, want ErrFaceScanBusy", err)
	}
}

// TestScanDisabledSaysSo keeps the settings page honest: with the feature off the
// button must explain itself instead of returning an empty success.
func TestScanDisabledSaysSo(t *testing.T) {
	r := newTestRuntime(t)
	r.cfg.Face.Enabled = false
	if _, err := r.ScanNativeFaces(context.Background(), 24, 40); err == nil {
		t.Fatalf("want an error when the face pass is disabled")
	}
}

// ---- the background consumer -------------------------------------------------

// startTestWorker runs the real consumer loop against a real store, with the
// recogniser and the per-event work replaced by the caller's fakes. Everything
// else — claiming, backoff, verdict writing, shutdown — is the production path.
func startTestWorker(t *testing.T, r *Runtime, event func(context.Context, *face.Engine, store.FaceScanTask) scanOutcome) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r.ctx, r.cancel = ctx, cancel
	r.cfg.Face.Enabled = true
	r.scanTestEngine = func() (*face.Engine, error) { return nil, nil }
	r.scanTestEvent = event
	r.startFaceWorker()
	t.Cleanup(func() {
		cancel()
		done := make(chan struct{})
		go func() { r.wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Errorf("the consumer did not stop after its context was cancelled")
		}
	})
}

// waitUntil polls until the condition holds. The consumer is a goroutine, so the
// only honest way to assert "it did the work" is to wait for the effect.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func testPersonEvent(t *testing.T, r *Runtime, startMS, endMS int64) int64 {
	t.Helper()
	id, err := r.st.InsertEvent(context.Background(), store.Event{
		LensID: "cam#1", Type: "person", StartMS: startMS, EndMS: endMS,
	})
	if err != nil {
		t.Fatalf("insert event: %v", err)
	}
	return id
}

// TestWorkerDrainsQueueWithoutAClient is the headline of this round: nobody
// clicks anything, and the queued event still gets done.
func TestWorkerDrainsQueueWithoutAClient(t *testing.T) {
	r := newTestRuntime(t)
	ctx := context.Background()
	now := time.Now()
	ev := testPersonEvent(t, r, now.Add(-time.Minute).UnixMilli(), now.UnixMilli())

	var ran atomic.Int32
	startTestWorker(t, r, func(_ context.Context, _ *face.Engine, task store.FaceScanTask) scanOutcome {
		if task.EventID != ev {
			t.Errorf("worker claimed event %d, want %d", task.EventID, ev)
		}
		ran.Add(1)
		return scanOutcome{frames: 3, faces: 1, stored: 1}
	})
	if _, err := r.st.EnqueueFaceScanTasks(ctx, now.Add(-time.Hour).UnixMilli(), "model-a", now.UnixMilli()); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	r.kickFaceWorker()
	waitUntil(t, "the queued event to be done", func() bool {
		stats, err := r.st.FaceScanTaskStats(ctx)
		return err == nil && stats[store.FaceScanDone] == 1
	})
	waitUntil(t, "the worker to count the event", func() bool {
		return r.FaceWorkerStatus().Processed == 1
	})
	if n := ran.Load(); n != 1 {
		t.Fatalf("the per-event work ran %d times, want 1", n)
	}
	w := r.FaceWorkerStatus()
	if w.Processed != 1 || w.LastError != "" {
		t.Fatalf("worker status = %+v, want one processed and no error", w)
	}
}

// TestWorkerPausesAndResumes: the brake keeps the rows and the resume wakes the
// consumer instead of waiting for the next due time.
func TestWorkerPausesAndResumes(t *testing.T) {
	r := newTestRuntime(t)
	ctx := context.Background()
	now := time.Now()
	testPersonEvent(t, r, now.Add(-time.Minute).UnixMilli(), now.UnixMilli())
	startTestWorker(t, r, func(context.Context, *face.Engine, store.FaceScanTask) scanOutcome {
		return scanOutcome{frames: 1, faces: 1, stored: 1}
	})
	r.PauseFaceScan()
	if _, err := r.st.EnqueueFaceScanTasks(ctx, now.Add(-time.Hour).UnixMilli(), "model-a", now.UnixMilli()); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	r.kickFaceWorker()
	time.Sleep(150 * time.Millisecond)
	if stats, _ := r.st.FaceScanTaskStats(ctx); stats[store.FaceScanPending] != 1 {
		t.Fatalf("a paused consumer claimed work: %v", stats)
	}
	if !r.FaceScanPaused() {
		t.Fatalf("FaceScanPaused should be true")
	}
	r.ResumeFaceScan()
	waitUntil(t, "the resumed consumer to finish the event", func() bool {
		stats, err := r.st.FaceScanTaskStats(ctx)
		return err == nil && stats[store.FaceScanDone] == 1
	})
}

// TestFailedInferenceIsNotDone covers the case the old pass got wrong in the most
// expensive way: the frame came out fine, the work after it failed, and the event
// was recorded as finished anyway.
func TestFailedInferenceIsNotDone(t *testing.T) {
	r := newTestRuntime(t)
	ctx := context.Background()
	now := time.Now()
	ev := testPersonEvent(t, r, now.Add(-time.Minute).UnixMilli(), now.UnixMilli())
	startTestWorker(t, r, func(context.Context, *face.Engine, store.FaceScanTask) scanOutcome {
		return scanOutcome{
			frames: 2,
			err:    errors.New("onnx: session run failed"),
			reason: store.ReasonUnknown,
		}
	})
	if _, err := r.st.EnqueueFaceScanTasks(ctx, now.Add(-time.Hour).UnixMilli(), "model-a", now.UnixMilli()); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	r.kickFaceWorker()
	// Wait for the verdict, not just for "pending": the row is pending before the
	// worker touches it, so waiting on the state alone would let the probe below
	// race the claim.
	waitUntil(t, "the failed event to be rescheduled", func() bool {
		q, err := r.st.FaceScanQueue(ctx, time.Now().UnixMilli())
		return err == nil && q.Pending == 1 && q.Reasons[store.ReasonUnknown] == 1
	})
	if stats, _ := r.st.FaceScanTaskStats(ctx); stats[store.FaceScanDone] != 0 {
		t.Fatalf("a failed inference was recorded as done: %v", stats)
	}
	// The event must not carry a verdict either: the list would show "no face"
	// for something nobody actually looked at.
	got, err := r.st.GetEvent(ctx, ev)
	if err != nil {
		t.Fatalf("get event: %v", err)
	}
	if got.FaceStatus != "" {
		t.Fatalf("face_status = %q after a failed inference, want empty", got.FaceStatus)
	}
	// It is scheduled, not spinning: the next claim before the backoff is a no-op.
	if _, ok, err := r.st.ClaimFaceScanTask(ctx, time.Now().UnixMilli(), "probe"); err != nil || ok {
		t.Fatalf("a backed-off row must not be claimable: ok=%v err=%v", ok, err)
	}
}

// TestInterruptedTaskResumesOnce: a claim left behind by a killed process is
// retried, and the retry does not duplicate the queue row or the business record.
func TestInterruptedTaskResumesOnce(t *testing.T) {
	r := newTestRuntime(t)
	ctx := context.Background()
	now := time.Now()
	ev := testPersonEvent(t, r, now.Add(-time.Minute).UnixMilli(), now.UnixMilli())
	// The claim is made a lease ago, which is what a killed process leaves behind:
	// a row in running with a claimed_ms older than scanLeaseMS.
	stale := now.Add(-time.Duration(scanLeaseMS)*time.Millisecond - time.Minute)
	if _, err := r.st.EnqueueFaceScanTasks(ctx, now.Add(-time.Hour).UnixMilli(), "model-a", stale.UnixMilli()); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if task, ok, err := r.st.ClaimFaceScanTask(ctx, stale.UnixMilli(), "killed"); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	} else if task.EventID != ev {
		t.Fatalf("claimed event %d, want %d", task.EventID, ev)
	}
	startTestWorker(t, r, func(context.Context, *face.Engine, store.FaceScanTask) scanOutcome {
		return scanOutcome{frames: 1, faces: 1, stored: 1}
	})
	// Recovery happens in the consumer, on its own, without a click.
	waitUntil(t, "the interrupted event to finish", func() bool {
		stats, err := r.st.FaceScanTaskStats(ctx)
		return err == nil && stats[store.FaceScanDone] == 1
	})
	q, err := r.st.FaceScanQueue(ctx, time.Now().UnixMilli())
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if q.Done != 1 || q.Pending != 0 || q.Running != 0 || q.Failed != 0 {
		t.Fatalf("queue = %+v, want exactly one done row", q)
	}
}

// TestWorkerYieldsToLiveViewers: a watching human outranks the backfill, but not
// forever — a camera with a permanent viewer still gets its history scanned.
func TestWorkerYieldsToLiveViewers(t *testing.T) {
	r := newTestRuntime(t)
	r.faceWorkerDefer()
	if r.deferExpired() {
		t.Fatalf("a fresh defer must not be expired")
	}
	r.scanStat.mu.Lock()
	r.scanStat.deferredSince = time.Now().Add(-scanMaxDefer - time.Second)
	r.scanStat.mu.Unlock()
	if !r.deferExpired() {
		t.Fatalf("after %v of deferring the consumer must take the queue back", scanMaxDefer)
	}
	if r.FaceWorkerStatus().Deferred != 1 {
		t.Fatalf("deferred counter = %d, want 1", r.FaceWorkerStatus().Deferred)
	}
}
