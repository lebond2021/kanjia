package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"kanjia/internal/store"
)

// The store test proves the transaction refuses a stale token. This one proves
// the runtime leaves nothing behind when it does: the crops a losing executor
// wrote must not stay on disk pointing at nothing.
func TestStalePassLeavesNoFilesOrRows(t *testing.T) {
	rt := newTestRuntime(t)
	st := rt.st
	ctx := context.Background()
	now := int64(1700000000000)
	ev := testPersonEvent(t, rt, now-60000, now-1000)

	if _, err := st.EnqueueFaceScanTasks(ctx, now-1000, "", now); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	first, ok, err := st.ClaimFaceScanTask(ctx, now, "executor-a")
	if err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	// The lease expires and another executor takes the event over.
	if _, err := st.RecoverFaceScanTasks(ctx, now+scanLeaseMS, scanLeaseMS); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if _, ok, err := st.ClaimFaceScanTask(ctx, now+scanLeaseMS, "executor-b"); err != nil || !ok {
		t.Fatalf("reclaim: ok=%v err=%v", ok, err)
	}

	// Executor A finally wakes up with a crop it wrote before the lease ran out.
	dir := t.TempDir()
	crop := filepath.Join(dir, "e1-0-stale.jpg")
	if err := os.WriteFile(crop, []byte("jpeg"), 0o644); err != nil {
		t.Fatalf("write crop: %v", err)
	}
	cand := store.FaceCandidate{
		EventID: ev, LensID: "cam#1", ThumbPath: crop,
		Vec: []byte{1, 2, 3, 4}, Score: 0.9, Quality: 0.9, State: "unknown", CreatedAt: now,
	}
	_, err = rt.commitScanPass(ctx, ev, first.ClaimToken, []store.FaceCandidate{cand}, nil,
		[]string{crop}, "unknown")
	if !errors.Is(err, store.ErrFaceScanClaimLost) {
		t.Fatalf("stale commit err = %v, want ErrFaceScanClaimLost", err)
	}
	if _, err := os.Stat(crop); !os.IsNotExist(err) {
		t.Fatalf("the stale crop is still on disk (stat err = %v)", err)
	}
	if n, err := st.CountFaceCandidates(ctx); err != nil || n != 0 {
		t.Fatalf("candidates = %d err=%v, want none", n, err)
	}
	got, err := st.GetEvent(ctx, ev)
	if err != nil {
		t.Fatalf("get event: %v", err)
	}
	if got.FaceStatus != "" {
		t.Fatalf("face_status = %q, want empty", got.FaceStatus)
	}
}

// A retry that re-writes the same sighting under a new generation must not
// leave the refused crop behind: the row already exists, so the file is garbage.
func TestRetryRemovesTheRefusedCrop(t *testing.T) {
	rt := newTestRuntime(t)
	st := rt.st
	ctx := context.Background()
	now := int64(1700000000000)
	ev := testPersonEvent(t, rt, now-60000, now-1000)
	vec := []byte{7, 7, 7, 7, 7, 7, 7, 7}

	if _, err := st.EnqueueFaceScanTasks(ctx, now-1000, "", now); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	task, ok, err := st.ClaimFaceScanTask(ctx, now, "executor-a")
	if err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	dir := t.TempDir()
	first := filepath.Join(dir, "e1-0-gen1.jpg")
	second := filepath.Join(dir, "e1-0-gen2.jpg")
	for _, p := range []string{first, second} {
		if err := os.WriteFile(p, []byte("jpeg"), 0o644); err != nil {
			t.Fatalf("write crop: %v", err)
		}
	}
	mk := func(p string) store.FaceCandidate {
		return store.FaceCandidate{EventID: ev, LensID: "cam#1", ThumbPath: p,
			Vec: vec, Score: 0.9, Quality: 0.9, State: "unknown", CreatedAt: now}
	}
	res, err := rt.commitScanPass(ctx, ev, task.ClaimToken, []store.FaceCandidate{mk(first)}, nil,
		[]string{first}, "unknown")
	if err != nil || res.Inserted != 1 {
		t.Fatalf("first pass = %+v err=%v", res, err)
	}
	res, err = rt.commitScanPass(ctx, ev, task.ClaimToken, []store.FaceCandidate{mk(second)}, nil,
		[]string{second}, "unknown")
	if err != nil {
		t.Fatalf("second pass: %v", err)
	}
	if res.Inserted != 0 {
		t.Fatalf("second pass inserted %d rows", res.Inserted)
	}
	if _, err := os.Stat(second); !os.IsNotExist(err) {
		t.Fatalf("the refused crop is still on disk (stat err = %v)", err)
	}
	if _, err := os.Stat(first); err != nil {
		t.Fatalf("the referenced crop was removed: %v", err)
	}
}
