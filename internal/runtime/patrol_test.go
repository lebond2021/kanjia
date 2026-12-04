package runtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"kanjia/internal/store"
)

func TestPatrolStorageFindsGapsAndCoverage(t *testing.T) {
	root := t.TempDir()
	rt, st := reconcileRuntime(t, root)
	now := time.Now().UnixMilli()
	// Two 10-minute segments with a 30-minute hole between them, inside the
	// last hour; the rest of the 7-day window is empty and shows up as gaps too.
	first := now - 60*time.Minute.Milliseconds()
	second := first + 40*time.Minute.Milliseconds()
	for i, start := range []int64{first, second} {
		path := filepath.Join(root, "cam1", "1", "20261202", "seg"+string(rune('a'+i))+".mp4")
		oldFile(t, path, 1024)
		if _, err := st.InsertSegment(context.Background(), store.Segment{
			LensID: "cam1#1", Path: path, StartMS: start,
			EndMS: start + 10*time.Minute.Milliseconds(), Bytes: 1024, Closed: true,
		}); err != nil {
			t.Fatalf("insert segment: %v", err)
		}
	}

	rep, err := rt.PatrolStorage(context.Background(), 1)
	if err != nil {
		t.Fatalf("patrol: %v", err)
	}
	if rep.Segments != 2 || len(rep.Lenses) != 1 {
		t.Fatalf("report = %+v", rep)
	}
	lens := rep.Lenses[0]
	if lens.Segments != 2 || lens.Bytes != 2048 {
		t.Fatalf("lens = %+v", lens)
	}
	// The 30-minute hole must be listed, and it must be the largest gap.
	var hole *PatrolGap
	for i := range lens.Gaps {
		if lens.Gaps[i].FromMS == first+10*time.Minute.Milliseconds() {
			hole = &lens.Gaps[i]
		}
	}
	if hole == nil {
		t.Fatalf("expected the 30-minute hole, got %+v", lens.Gaps)
	}
	if hole.Minutes != 30 {
		t.Fatalf("hole minutes = %d", hole.Minutes)
	}
	if rep.CoveragePct <= 0 || rep.CoveragePct >= 5 {
		t.Fatalf("coverage = %.3f", rep.CoveragePct)
	}
}

func TestPatrolStorageCountsDiskMismatches(t *testing.T) {
	root := t.TempDir()
	rt, st := reconcileRuntime(t, root)
	now := time.Now().UnixMilli()

	indexed := filepath.Join(root, "cam1", "1", "20261202", "indexed.mp4")
	oldFile(t, indexed, 4096)
	if _, err := st.InsertSegment(context.Background(), store.Segment{
		LensID: "cam1#1", Path: indexed, StartMS: now - 60000, EndMS: now, Closed: true,
	}); err != nil {
		t.Fatalf("insert segment: %v", err)
	}
	// A file on disk that the index never learned about, plus a zero-byte one.
	oldFile(t, filepath.Join(root, "cam1", "1", "20261202", "orphan.mp4"), 512)
	oldFile(t, filepath.Join(root, "cam1", "1", "20261202", "empty.mp4"), 0)
	// An index row whose file is gone.
	if _, err := st.InsertSegment(context.Background(), store.Segment{
		LensID: "cam2#1", Path: filepath.Join(root, "cam2", "1", "20261202", "gone.mp4"),
		StartMS: now - 30000, EndMS: now, Closed: true,
	}); err != nil {
		t.Fatalf("insert segment: %v", err)
	}
	if err := os.Remove(indexed); err != nil {
		t.Fatalf("remove: %v", err)
	}

	rep, err := rt.PatrolStorage(context.Background(), 1)
	if err != nil {
		t.Fatalf("patrol: %v", err)
	}
	if rep.OrphanFiles != 2 {
		t.Fatalf("orphans = %d", rep.OrphanFiles)
	}
	if rep.ZeroByteFile != 1 {
		t.Fatalf("zero byte = %d", rep.ZeroByteFile)
	}
	if rep.MissingFiles != 2 { // indexed.mp4 removed, gone.mp4 never existed
		t.Fatalf("missing = %d", rep.MissingFiles)
	}
	if rep.DiskBytes != 512 {
		t.Fatalf("disk bytes = %d", rep.DiskBytes)
	}
}

