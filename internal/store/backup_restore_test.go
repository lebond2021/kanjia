package store

import (
	"context"
	"path/filepath"
	"testing"
)

// The upgrade drill needs a backup that is provably consistent, because the
// rollback story is "restore the file you took before upgrading". The application
// already takes that snapshot with VACUUM INTO (internal/httpapi/handlers_backup.go),
// so the drill uses the same primitive rather than a raw file copy: a copy of a
// database that has a WAL is not a backup.
func TestBackupAndRestoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "kanjia.db")
	buildV0351(t, path)

	s, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := s.EnqueueFaceScanTasks(ctx, 0, "arcface-r50", 1700000100000); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	backup := filepath.Join(dir, "backup.db")
	if _, err := s.ExecWrite(ctx, `VACUUM INTO ?`, backup); err != nil {
		t.Fatalf("vacuum into: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Restoring means opening the copy as the live database. It has to come up
	// with the same rows and the same queue.
	restored, err := Open(backup)
	if err != nil {
		t.Fatalf("open the restored copy: %v", err)
	}
	defer restored.Close()

	var integrity string
	if err := restored.db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); err != nil {
		t.Fatalf("integrity_check: %v", err)
	}
	if integrity != "ok" {
		t.Fatalf("restored copy integrity = %q", integrity)
	}

	for _, c := range []struct {
		q    string
		want int
	}{
		{`SELECT COUNT(*) FROM persons`, 1},
		{`SELECT COUNT(*) FROM faces`, 1},
		{`SELECT COUNT(*) FROM face_labels`, 1},
		{`SELECT COUNT(*) FROM face_candidates`, 1},
		{`SELECT COUNT(*) FROM events`, 5},
		{`SELECT COUNT(*) FROM face_scan_tasks`, 4},
	} {
		var got int
		if err := restored.db.QueryRowContext(ctx, c.q).Scan(&got); err != nil {
			t.Fatalf("count %q: %v", c.q, err)
		}
		if got != c.want {
			t.Errorf("%s = %d, want %d", c.q, got, c.want)
		}
	}

	// And the queue in the copy is still usable: a claim works, which means the
	// claim index survived the backup.
	if _, ok, err := restored.ClaimFaceScanTask(ctx, 1700000200000, "restore-test"); err != nil || !ok {
		t.Fatalf("claim from the restored copy: ok=%v err=%v", ok, err)
	}
}
