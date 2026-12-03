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

// archiveTestRuntime builds a runtime whose recordings and archive live in two
// separate temp dirs, so a copy is really a cross-directory copy.
func archiveTestRuntime(t *testing.T, move bool, afterDays int) (*Runtime, *store.Store, string, string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	rec := t.TempDir()
	arch := t.TempDir()
	cfg := config.Default()
	cfg.Storage.RecordingsDir = rec
	cfg.Storage.ArchiveDir = arch
	cfg.Storage.ArchiveAfterDays = afterDays
	cfg.Storage.ArchiveMove = move
	rt := &Runtime{
		cfg: cfg,
		st:  st,
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	return rt, st, rec, arch
}

// seedSegment writes a file under the recordings dir and indexes it as closed.
func seedSegment(t *testing.T, st *store.Store, rec string, name string, body string, endMS int64) store.Segment {
	t.Helper()
	path := filepath.Join(rec, "cam", "1", "20261204", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	seg := store.Segment{
		LensID: "cam#1", StartMS: endMS - 60000, EndMS: endMS,
		Path: path, Bytes: int64(len(body)), Closed: true,
	}
	id, err := st.InsertSegment(context.Background(), seg)
	if err != nil {
		t.Fatalf("insert segment: %v", err)
	}
	seg.ID = id
	return seg
}

func TestArchiveCopiesOldSegments(t *testing.T) {
	rt, st, rec, arch := archiveTestRuntime(t, false, 7)
	old := time.Now().Add(-30 * 24 * time.Hour).UnixMilli()
	fresh := time.Now().UnixMilli()
	oldSeg := seedSegment(t, st, rec, "old.mp4", "old-body", old)
	seedSegment(t, st, rec, "fresh.mp4", "fresh-body", fresh)

	rep, err := rt.ArchiveNow(context.Background())
	if err != nil {
		t.Fatalf("archive: %v", err)
	}
	if rep.Candidates != 1 || rep.Copied != 1 || rep.Moved != 0 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	rel, _ := filepath.Rel(rec, oldSeg.Path)
	dest := filepath.Join(arch, rel)
	if body, err := os.ReadFile(dest); err != nil || string(body) != "old-body" {
		t.Fatalf("archive copy missing or wrong: %v %q", err, body)
	}
	// Copy mode keeps the local file and the row pointing at it.
	if _, err := os.Stat(oldSeg.Path); err != nil {
		t.Fatalf("local file should stay in copy mode: %v", err)
	}
	if segs, _ := st.SegmentsToArchive(context.Background(), fresh, 10); len(segs) != 0 {
		t.Fatalf("archived segment offered again: %+v", segs)
	}
}

func TestArchiveMoveRepointsAndDeletes(t *testing.T) {
	rt, st, rec, arch := archiveTestRuntime(t, true, 7)
	old := time.Now().Add(-30 * 24 * time.Hour).UnixMilli()
	seg := seedSegment(t, st, rec, "old.mp4", "old-body", old)

	rep, err := rt.ArchiveNow(context.Background())
	if err != nil {
		t.Fatalf("archive: %v", err)
	}
	if rep.Copied != 1 || rep.Moved != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if _, err := os.Stat(seg.Path); !os.IsNotExist(err) {
		t.Fatalf("local file should be gone in move mode: %v", err)
	}
	rel, _ := filepath.Rel(rec, seg.Path)
	if _, err := os.Stat(filepath.Join(arch, rel)); err != nil {
		t.Fatalf("archive copy missing: %v", err)
	}
	var path string
	if err := st.DB().QueryRow(`SELECT path FROM segments WHERE id = ?`, seg.ID).Scan(&path); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if path != filepath.Join(arch, rel) {
		t.Fatalf("row still points at the old path: %s", path)
	}
}

func TestArchiveSkipsCopiesAlreadyThere(t *testing.T) {
	rt, st, rec, arch := archiveTestRuntime(t, false, 7)
	old := time.Now().Add(-30 * 24 * time.Hour).UnixMilli()
	seg := seedSegment(t, st, rec, "old.mp4", "old-body", old)

	rel, _ := filepath.Rel(rec, seg.Path)
	dest := filepath.Join(arch, rel)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(dest, []byte("old-body"), 0o644); err != nil {
		t.Fatalf("seed copy: %v", err)
	}

	rep, err := rt.ArchiveNow(context.Background())
	if err != nil {
		t.Fatalf("archive: %v", err)
	}
	if rep.Present != 1 || rep.Copied != 0 {
		t.Fatalf("expected the existing copy to be recognised: %+v", rep)
	}
}

func TestArchiveRefusesWhenOff(t *testing.T) {
	rt, _, _, _ := archiveTestRuntime(t, false, 0)
	if _, err := rt.ArchiveNow(context.Background()); err == nil {
		t.Fatal("expected an error when archive_after_days is 0")
	}
	rt.cfg.Storage.ArchiveAfterDays = 7
	rt.cfg.Storage.ArchiveDir = ""
	if _, err := rt.ArchiveNow(context.Background()); err == nil {
		t.Fatal("expected an error when archive_dir is empty")
	}
}
