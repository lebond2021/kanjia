package runtime

import (
	"context"
	"hash/fnv"
	"os"
	"path/filepath"
	"testing"

	"kanjia/internal/store"
)

// candidateWithPath builds a candidate whose vector is derived from its path, so
// two candidates in the same event are two sightings rather than one duplicate.
func candidateWithPath(eventID int64, path string) store.FaceCandidate {
	sum := fnv.New64a()
	_, _ = sum.Write([]byte(path))
	seed := sum.Sum64()
	raw := make([]byte, 128*4)
	for i := range raw {
		raw[i] = byte(seed >> (8 * uint(i%8)))
	}
	return store.FaceCandidate{
		EventID: eventID, LensID: "cam#1", ThumbPath: path,
		Vec: raw, Score: 0.9, Quality: 0.8,
	}
}

// The reconciliation must tell the two failures apart: a file nobody points at,
// and a row that points at nothing. Counting only one of them is how a faces
// directory silently diverges from the database.
func TestFaceFilesReconcileSeparatesOrphansFromMissing(t *testing.T) {
	rt := newTestRuntime(t)
	dir := t.TempDir()
	rt.cfg.DataDir = dir
	facesDir := filepath.Join(dir, "faces")
	if err := os.Mkdir(facesDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// One candidate whose picture exists, one whose picture is gone, and one
	// file that no row mentions.
	ev := testPersonEvent(t, rt, 1700000000000, 1700000060000)
	good := filepath.Join(facesDir, "e1-0.jpg")
	if err := os.WriteFile(good, []byte("jpeg"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	orphan := filepath.Join(facesDir, "e2-0.jpg")
	if err := os.WriteFile(orphan, []byte("jpeg"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	// A half-written file from an interrupted pass: counted as temp, not as
	// garbage, because the writer may still be renaming it.
	if err := os.WriteFile(good+".tmp", []byte("partial"), 0o644); err != nil {
		t.Fatalf("write tmp: %v", err)
	}

	ctx := context.Background()
	if _, err := rt.st.InsertFaceCandidate(ctx, candidateWithPath(ev, good)); err != nil {
		t.Fatalf("candidate: %v", err)
	}
	if _, err := rt.st.InsertFaceCandidate(ctx, candidateWithPath(ev, filepath.Join(facesDir, "gone.jpg"))); err != nil {
		t.Fatalf("candidate 2: %v", err)
	}

	rep, err := rt.ReconcileFaceFiles(ctx)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if !rep.DryRun {
		t.Fatal("the survey must be a dry run")
	}
	if rep.Referenced != 1 {
		t.Fatalf("referenced = %d, want 1", rep.Referenced)
	}
	if rep.Orphans != 1 {
		t.Fatalf("orphans = %d, want 1 (%v)", rep.Orphans, rep.SampleOrphans)
	}
	if rep.Missing != 1 {
		t.Fatalf("missing = %d, want 1 (%v)", rep.Missing, rep.SampleMissing)
	}
	if rep.Temp != 1 {
		t.Fatalf("temp = %d, want 1 (a .tmp must not be counted as an orphan)", rep.Temp)
	}
	if len(rep.SampleOrphans) != 1 || rep.SampleOrphans[0] != "e2-0.jpg" {
		t.Fatalf("sample orphans = %v", rep.SampleOrphans)
	}
	// The sample names a row, not a path: the report must not leak the layout.
	if len(rep.SampleMissing) != 1 || rep.SampleMissing[0][:len("candidate:")] != "candidate:" {
		t.Fatalf("sample missing = %v", rep.SampleMissing)
	}
}

// An absent faces directory is not an error: it means every reference is
// missing, which is exactly what a half-restored backup looks like.
func TestFaceFilesReconcileWithoutADirectory(t *testing.T) {
	rt := newTestRuntime(t)
	rt.cfg.DataDir = t.TempDir()
	ev := testPersonEvent(t, rt, 1700000000000, 1700000060000)
	ctx := context.Background()
	if _, err := rt.st.InsertFaceCandidate(ctx, candidateWithPath(ev, filepath.Join(rt.cfg.DataDir, "faces", "e1-0.jpg"))); err != nil {
		t.Fatalf("candidate: %v", err)
	}
	rep, err := rt.ReconcileFaceFiles(ctx)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if rep.Missing != 1 {
		t.Fatalf("missing = %d, want 1", rep.Missing)
	}
	if rep.Scanned != 0 {
		t.Fatalf("scanned = %d, want 0", rep.Scanned)
	}
}

// Cancelling the survey must stop it rather than run to completion.
func TestFaceFilesReconcileHonoursCancel(t *testing.T) {
	rt := newTestRuntime(t)
	dir := t.TempDir()
	rt.cfg.DataDir = dir
	facesDir := filepath.Join(dir, "faces")
	if err := os.Mkdir(facesDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	for i := 0; i < 50; i++ {
		if err := os.WriteFile(filepath.Join(facesDir, "x.jpg"), []byte("x"), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := rt.ReconcileFaceFiles(ctx); err == nil {
		t.Fatal("a cancelled survey must report the cancellation")
	}
}
