package restore

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func TestApplyStagesNothingTwice(t *testing.T) {
	data := t.TempDir()
	applied, err := Apply(data, filepath.Join(data, "config.yaml"), filepath.Join(data, "kanjia.db"), nil)
	if err != nil || applied {
		t.Fatalf("empty pending dir: applied=%v err=%v", applied, err)
	}
}

func TestApplyReplacesAndKeepsPrevious(t *testing.T) {
	data := t.TempDir()
	db := filepath.Join(data, "kanjia.db")
	cfgPath := filepath.Join(data, "config.yaml")
	write(t, db, "old-db")
	write(t, db+"-wal", "stale wal")
	write(t, cfgPath, "old-config")

	pending := PendingDir(data)
	write(t, filepath.Join(pending, "kanjia.db"), "new-db")
	write(t, filepath.Join(pending, "config.yaml"), "new-config")

	applied, err := Apply(data, cfgPath, db, nil)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !applied {
		t.Fatalf("nothing applied")
	}
	if got := read(t, db); got != "new-db" {
		t.Fatalf("db not replaced: %q", got)
	}
	if got := read(t, cfgPath); got != "new-config" {
		t.Fatalf("config not replaced: %q", got)
	}
	if _, err := os.Stat(db + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("stale wal survived")
	}
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Fatalf("pending dir not cleaned")
	}

	// The previous files must be recoverable.
	backups, err := filepath.Glob(filepath.Join(data, "backup", "pre-restore-*", "kanjia.db"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("backup missing: %v %v", backups, err)
	}
	b, err := os.Open(backups[0])
	if err != nil {
		t.Fatalf("open backup: %v", err)
	}
	defer b.Close()
	body, _ := io.ReadAll(b)
	if string(body) != "old-db" {
		t.Fatalf("backup content: %q", body)
	}

	// Second call is a no-op: the pending dir is gone.
	if applied, err := Apply(data, cfgPath, db, nil); err != nil || applied {
		t.Fatalf("second apply: %v %v", applied, err)
	}
}
