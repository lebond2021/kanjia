package runtime

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"kanjia/internal/config"
	"kanjia/internal/store"
)

func reconcileRuntime(t *testing.T, root string) (*Runtime, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Storage.RecordingsDir = root
	return &Runtime{cfg: cfg, st: st, log: slog.New(slog.NewTextHandler(io.Discard, nil))}, st
}

// oldFile writes a file with an mtime far enough in the past that the
// reconciler treats it as finished.
func oldFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
}

func TestParseRecordingPath(t *testing.T) {
	root := filepath.Join("data", "recordings")
	lens, start, ok := parseRecordingPath(root, filepath.Join(root, "cam1", "2", "20261201", "143033.mp4"))
	if !ok {
		t.Fatal("expected a valid path")
	}
	if lens != "cam1#2" {
		t.Fatalf("lens = %q", lens)
	}
	want := time.Date(2026, 12, 1, 14, 30, 33, 0, time.Local).UnixMilli()
	if start != want {
		t.Fatalf("start = %d, want %d", start, want)
	}
	for _, bad := range []string{
		filepath.Join(root, "cam1", "20261201", "143033.mp4"),
		filepath.Join(root, "cam1", "2", "2026-12-01", "143033.mp4"),
		filepath.Join(root, "cam1", "2", "20261201", "1430.mp4"),
		filepath.Join(root, "cam1", "2", "20261201", "143033.txt"),
	} {
		if _, _, ok := parseRecordingPath(root, bad); ok {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
}

func TestReconcileAdoptsFilesAndDropsGhostRows(t *testing.T) {
	root := t.TempDir()
	rt, st := reconcileRuntime(t, root)
	ctx := context.Background()

	adopt := filepath.Join(root, "cam1", "1", "20261201", "120000.mp4")
	oldFile(t, adopt, 4096)
	// Fresh files belong to a running recorder and must be left alone.
	fresh := filepath.Join(root, "cam1", "1", "20261201", "235959.mp4")
	if err := os.MkdirAll(filepath.Dir(fresh), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fresh, make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}

	ghost := filepath.Join(root, "cam1", "1", "20261130", "090000.mp4")
	if _, err := st.InsertSegment(ctx, store.Segment{
		LensID: "cam1#1", Path: ghost,
		StartMS: time.Now().Add(-48 * time.Hour).UnixMilli(),
		EndMS:   time.Now().Add(-48*time.Hour + time.Minute).UnixMilli(),
	}); err != nil {
		t.Fatalf("seed ghost: %v", err)
	}

	dry, err := rt.ReconcileRecordings(ctx, true)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if dry.Indexed != 1 || dry.DeletedRows != 1 {
		t.Fatalf("dry run report = %+v", dry)
	}
	if stats, _ := st.SegmentUsage(ctx, ""); stats.Count != 1 {
		t.Fatalf("dry run must not write, segments = %d", stats.Count)
	}

	rep, err := rt.ReconcileRecordings(ctx, false)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if rep.Indexed != 1 || rep.DeletedRows != 1 {
		t.Fatalf("report = %+v", rep)
	}
	segs, err := st.ListSegments(ctx, store.SegmentRange{LensID: "cam1#1", Limit: 10})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(segs) != 1 || segs[0].Path != adopt {
		t.Fatalf("segments = %+v", segs)
	}
	if !segs[0].Closed || segs[0].EndMS <= segs[0].StartMS {
		t.Fatalf("adopted segment not closed or zero length: %+v", segs[0])
	}
	if last := rt.LastReconcile(); last == nil || last.Indexed != 1 {
		t.Fatalf("LastReconcile = %+v", last)
	}
}

func TestReconcileSkipsUnreadableTree(t *testing.T) {
	rt, _ := reconcileRuntime(t, filepath.Join(t.TempDir(), "missing"))
	if _, err := rt.ReconcileRecordings(context.Background(), true); err != nil {
		t.Fatalf("missing dir should be an empty sweep, got %v", err)
	}
}

func TestReconcileClipsBothDirections(t *testing.T) {
	root := t.TempDir()
	rt, st := reconcileRuntime(t, root)
	ctx := context.Background()

	clips := rt.cfg.ClipsDir()
	orphan := filepath.Join(clips, "orphan.mp4")
	oldFile(t, orphan, 2048)
	kept := filepath.Join(clips, "kept.mp4")
	oldFile(t, kept, 2048)

	keepID, err := st.InsertEvent(ctx, store.Event{LensID: "cam1#1", Type: "person", StartMS: 1000, EndMS: 2000})
	if err != nil {
		t.Fatalf("insert event: %v", err)
	}
	if err := st.UpdateEventClip(ctx, keepID, kept); err != nil {
		t.Fatalf("set clip: %v", err)
	}
	goneID, err := st.InsertEvent(ctx, store.Event{LensID: "cam1#1", Type: "person", StartMS: 3000, EndMS: 4000})
	if err != nil {
		t.Fatalf("insert event: %v", err)
	}
	if err := st.UpdateEventClip(ctx, goneID, filepath.Join(clips, "deleted.mp4")); err != nil {
		t.Fatalf("set missing clip: %v", err)
	}

	rep, err := rt.ReconcileRecordings(ctx, false)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if rep.DeletedClips != 1 || rep.ClearedClips != 1 {
		t.Fatalf("clip report = %+v", rep)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("orphan clip still on disk")
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("referenced clip removed: %v", err)
	}
	ev, err := st.GetEvent(ctx, goneID)
	if err != nil {
		t.Fatalf("get event: %v", err)
	}
	if ev.ClipPath != "" {
		t.Fatalf("stale clip path kept: %q", ev.ClipPath)
	}
}
