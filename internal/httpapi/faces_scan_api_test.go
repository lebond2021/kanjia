package httpapi

import (
	"context"
	"net/http"
	"testing"

	"kanjia/internal/runtime"
	"kanjia/internal/store"
)

// scanLive answers the four face-scan methods this file exercises and records
// what the handler asked for, so the test can prove the request body survives
// parsing and that pause/resume actually reach the runtime.
type scanLive struct {
	Live

	scanCalls  int
	lastHours  int
	lastLimit  int
	requeued   int64
	requeueErr error
	paused     bool
	queue      *store.FaceScanQueueStats
	worker     *runtime.FaceWorkerStatus
}

func (s *scanLive) ScanNativeFaces(_ context.Context, hours, limit int) (runtime.NativeScanResult, error) {
	s.scanCalls++
	s.lastHours, s.lastLimit = hours, limit
	return runtime.NativeScanResult{
		Hours: hours, Queued: 12, Scanned: 3, Stored: 2, Merged: 1,
		Blocked: 4, Failed: 2, Permanent: 1, Pending: 7, Done: 5,
		Requeued: s.requeued,
	}, nil
}

func (s *scanLive) RetryFaceScanFailures(_ context.Context, hours int, reasons []string) (int64, error) {
	s.scanCalls++
	s.lastHours = hours
	if s.requeueErr != nil {
		return 0, s.requeueErr
	}
	return s.requeued, nil
}

func (s *scanLive) PauseFaceScan()  { s.paused = true }
func (s *scanLive) ResumeFaceScan() { s.paused = false }

func (s *scanLive) CancelFaceScan(_ context.Context, hours int) (int64, error) {
	s.scanCalls++
	s.lastHours = hours
	return 4, nil
}

func (s *scanLive) FaceStatus(context.Context) runtime.FaceStatus {
	return runtime.FaceStatus{
		Enabled: true,
		Ready:   true,
		Persons: 2,
		Faces:   3,
		Queue:   s.queue,
		Worker: &runtime.FaceWorkerStatus{
			Running:   true,
			Paused:    s.paused,
			LastRunMS: 1_700_000_000_000,
			LastTasks: 3,
			Processed: 11,
			Deferred:  2,
		},
	}
}

// TestFaceScanEndpointReportsEveryOutcome is the API half of the "frontend and
// API agree on task state" requirement: every counter the settings page prints
// has to arrive with a name the page knows, and the queue/worker block has to be
// in the same payload as the rest of the face status.
func TestFaceScanEndpointReportsEveryOutcome(t *testing.T) {
	live := &scanLive{queue: &store.FaceScanQueueStats{
		Pending: 7, Running: 1, Done: 5, Failed: 2, Due: 3, Waiting: 4, Blocked: 4,
		Reasons: map[string]int{store.ReasonMountMissing: 3, store.ReasonCorrupt: 1},
	}}
	h := newHarnessWith(t, live)
	token := h.login(t)

	res, body := h.do(t, http.MethodPost, "/api/faces/scan", token, map[string]any{
		"hours": 6, "limit": 5,
	})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("scan: %d %v", res.StatusCode, body)
	}
	if live.lastHours != 6 || live.lastLimit != 5 {
		t.Errorf("handler asked for hours=%d limit=%d, want 6/5", live.lastHours, live.lastLimit)
	}
	result, _ := body["result"].(map[string]any)
	for _, key := range []string{
		"queued", "scanned", "stored", "merged", "rejected", "skipped",
		"failed", "permanent", "blocked", "cancelled", "done", "pending", "requeued",
	} {
		if _, ok := result[key]; !ok {
			t.Errorf("result has no %q — the settings page prints it", key)
		}
	}
	if got, _ := result["blocked"].(float64); got != 4 {
		t.Errorf("blocked = %v, want 4", result["blocked"])
	}

	// The status endpoint must carry the queue and the worker next to the
	// engine state; without them the page cannot say why nothing is moving.
	res, body = h.do(t, http.MethodGet, "/api/faces/status", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status: %d %v", res.StatusCode, body)
	}
	q, _ := body["queue"].(map[string]any)
	if q == nil {
		t.Fatal("status has no queue block")
	}
	if got, _ := q["pending"].(float64); got != 7 {
		t.Errorf("queue.pending = %v, want 7", q["pending"])
	}
	if got, _ := q["blocked"].(float64); got != 4 {
		t.Errorf("queue.blocked = %v, want 4", q["blocked"])
	}
	reasons, _ := q["reasons"].(map[string]any)
	if got, _ := reasons[store.ReasonMountMissing].(float64); got != 3 {
		t.Errorf("queue.reasons[mount_missing] = %v, want 3", reasons[store.ReasonMountMissing])
	}
	w, _ := body["worker"].(map[string]any)
	if w == nil {
		t.Fatal("status has no worker block")
	}
	if paused, _ := w["paused"].(bool); paused {
		t.Error("worker.paused = true before any pause")
	}
	if running, _ := w["running"].(bool); !running {
		t.Error("worker.running = false, want true")
	}
}

// TestFaceScanPauseResumeRoundTrips proves the two switches actually flip the
// runtime state instead of only returning 200.
func TestFaceScanPauseResumeRoundTrips(t *testing.T) {
	live := &scanLive{}
	h := newHarnessWith(t, live)
	token := h.login(t)

	for _, step := range []struct {
		path string
		want bool
	}{
		{"/api/faces/scan/pause", true},
		{"/api/faces/scan/resume", false},
	} {
		res, body := h.do(t, http.MethodPost, step.path, token, nil)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %v", step.path, res.StatusCode, body)
		}
		if paused, _ := body["paused"].(bool); paused != step.want {
			t.Errorf("%s returned paused=%v, want %v", step.path, paused, step.want)
		}
		if live.paused != step.want {
			t.Errorf("%s left runtime paused=%v, want %v", step.path, live.paused, step.want)
		}
	}
}

// TestFaceScanNeedsWriteAccess is the permission half: a viewer account may look
// at the queue but must not start, pause or re-queue work on the server.
func TestFaceScanNeedsWriteAccess(t *testing.T) {
	live := &scanLive{}
	h := newHarnessWith(t, live)
	admin := h.login(t)

	if res, body := h.do(t, http.MethodPost, "/api/users", admin, map[string]string{
		"username": "gran", "password": "gran-seed-1234", "role": "viewer",
	}); res.StatusCode != http.StatusCreated {
		t.Fatalf("create viewer: %d %v", res.StatusCode, body)
	}
	viewer := loginAs(t, h, "gran", "gran-seed-1234")
	if res, body := h.do(t, http.MethodPost, "/api/auth/password", viewer, map[string]string{
		"old": "gran-seed-1234", "new": "viewer-pass-5678",
	}); res.StatusCode != http.StatusOK {
		t.Fatalf("viewer password change: %d %v", res.StatusCode, body)
	}
	viewer = loginAs(t, h, "gran", "viewer-pass-5678")

	for _, path := range []string{
		"/api/faces/scan",
		"/api/faces/scan/pause",
		"/api/faces/scan/resume",
		"/api/faces/scan/cancel",
	} {
		res, body := h.do(t, http.MethodPost, path, viewer, map[string]any{})
		if res.StatusCode != http.StatusForbidden {
			t.Fatalf("%s as viewer: %d %v, want 403", path, res.StatusCode, body)
		}
		if code, _ := body["code"].(string); code != "read_only" {
			t.Errorf("%s code = %v, want read_only", path, body["code"])
		}
	}

	// Reading is still allowed, otherwise the page would break for viewers.
	if res, body := h.do(t, http.MethodGet, "/api/faces/status", viewer, nil); res.StatusCode != http.StatusOK {
		t.Fatalf("status as viewer: %d %v", res.StatusCode, body)
	}
	if live.scanCalls != 0 {
		t.Errorf("scanCalls = %d, a rejected request must not reach the runtime", live.scanCalls)
	}
}

// Cancel is the operator giving up on the waiting work, so the endpoint has to
// report how much it dropped and pass the window through unchanged.
func TestFaceScanCancelReportsWhatItDropped(t *testing.T) {
	live := &scanLive{}
	h := newHarnessWith(t, live)
	admin := h.login(t)

	res, body := h.do(t, http.MethodPost, "/api/faces/scan/cancel", admin, map[string]any{"hours": 6})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("cancel: %d %v", res.StatusCode, body)
	}
	if n, _ := body["cancelled"].(float64); n != 4 {
		t.Fatalf("cancelled = %v, want 4", body["cancelled"])
	}
	if live.lastHours != 6 {
		t.Fatalf("hours passed = %d, want 6", live.lastHours)
	}
}

// reconcileLive answers the face-file survey with fixed counts.
type reconcileLive struct {
	Live
	calls int
	last  runtime.FaceFilesReport
}

func (r *reconcileLive) ReconcileFaceFiles(context.Context) (runtime.FaceFilesReport, error) {
	r.calls++
	r.last = runtime.FaceFilesReport{
		DryRun: true, Scanned: 40, Referenced: 30, Orphans: 6, Missing: 3, Temp: 1, Refs: 33,
		SampleOrphans: []string{"e900-0.jpg"}, SampleMissing: []string{"candidate:41"},
	}
	return r.last, nil
}

// The survey is admin-only, read-only, and refuses a request to delete rather
// than quietly ignoring the flag.
func TestFaceFilesReconcileIsAdminOnlyAndReadOnly(t *testing.T) {
	live := &reconcileLive{}
	h := newHarnessWith(t, live)
	admin := h.login(t)

	res, body := h.do(t, http.MethodPost, "/api/faces/files/reconcile", admin, map[string]any{})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("reconcile: %d %v", res.StatusCode, body)
	}
	result, _ := body["result"].(map[string]any)
	if result == nil {
		t.Fatalf("no result in %v", body)
	}
	if got, _ := result["orphans"].(float64); int(got) != 6 {
		t.Errorf("orphans = %v, want 6", result["orphans"])
	}
	if got, _ := result["missing"].(float64); int(got) != 3 {
		t.Errorf("missing = %v, want 3", result["missing"])
	}
	if dry, ok := result["dry_run"].(bool); !ok || !dry {
		t.Errorf("dry_run = %v, want true", result["dry_run"])
	}

	// Asking for a real deletion is refused: there is no code path behind it.
	res, body = h.do(t, http.MethodPost, "/api/faces/files/reconcile", admin, map[string]any{"dry_run": false})
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("dry_run=false: %d %v, want 400", res.StatusCode, body)
	}
	if code, _ := body["code"].(string); code != "read_only" {
		t.Errorf("code = %v, want read_only", body["code"])
	}

	// A viewer cannot even ask.
	if res, _ := h.do(t, http.MethodPost, "/api/users", admin, map[string]string{
		"username": "gran2", "password": "gran-seed-1234", "role": "viewer",
	}); res.StatusCode != http.StatusCreated {
		t.Fatalf("create viewer: %d", res.StatusCode)
	}
	viewer := loginAs(t, h, "gran2", "gran-seed-1234")
	if res, body := h.do(t, http.MethodPost, "/api/auth/password", viewer, map[string]string{
		"old": "gran-seed-1234", "new": "viewer-pass-5678",
	}); res.StatusCode != http.StatusOK {
		t.Fatalf("viewer password change: %d %v", res.StatusCode, body)
	}
	viewer = loginAs(t, h, "gran2", "viewer-pass-5678")
	if res, body := h.do(t, http.MethodPost, "/api/faces/files/reconcile", viewer, map[string]any{}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer reconcile: %d %v, want 403", res.StatusCode, body)
	}
	if live.calls != 1 {
		t.Errorf("survey ran %d times, want 1 (the refusals must not reach the runtime)", live.calls)
	}
}
