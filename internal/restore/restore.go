// Package restore applies a backup archive staged by the HTTP layer. The swap
// happens on the next boot, before SQLite is opened, so no live writer can ever
// see a half-replaced database.
package restore

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// PendingDir is where an uploaded archive is unpacked and validated.
func PendingDir(dataDir string) string { return filepath.Join(dataDir, "restore-pending") }

// Apply moves a staged backup into place. It returns true when something was
// applied, so the caller can log it loudly.
func Apply(dataDir, cfgPath, dbPath string, log *slog.Logger) (bool, error) {
	dir := PendingDir(dataDir)
	newDB := filepath.Join(dir, "kanjia.db")
	newCfg := filepath.Join(dir, "config.yaml")
	if _, err := os.Stat(newDB); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// Nothing staged. Remove a half-written directory if one is lying
			// around so the next upload starts clean.
			if _, e := os.Stat(dir); e == nil {
				_ = os.RemoveAll(dir)
			}
			return false, nil
		}
		return false, fmt.Errorf("restore: inspect pending db: %w", err)
	}

	keepDir := filepath.Join(dataDir, "backup", "pre-restore-"+time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(keepDir, 0o755); err != nil {
		return false, fmt.Errorf("restore: mkdir %s: %w", keepDir, err)
	}
	if err := copyFile(dbPath, filepath.Join(keepDir, "kanjia.db")); err != nil {
		return false, fmt.Errorf("restore: keep old db: %w", err)
	}
	if _, err := os.Stat(cfgPath); err == nil {
		if err := copyFile(cfgPath, filepath.Join(keepDir, "config.yaml")); err != nil {
			return false, fmt.Errorf("restore: keep old config: %w", err)
		}
	}

	// SQLite sidecars belong to the old database; leaving them would make the
	// restored file look corrupt.
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(dbPath + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("restore: remove %s: %w", dbPath+suffix, err)
		}
	}
	if err := copyFile(newDB, dbPath); err != nil {
		return false, fmt.Errorf("restore: install db: %w", err)
	}
	if _, err := os.Stat(newCfg); err == nil {
		if err := copyFile(newCfg, cfgPath); err != nil {
			return false, fmt.Errorf("restore: install config: %w", err)
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return true, fmt.Errorf("restore: cleanup pending: %w", err)
	}
	if log != nil {
		log.Info("backup restored", "kept_previous_in", keepDir, "db", dbPath)
	}
	return true, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
