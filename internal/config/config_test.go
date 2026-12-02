package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultIsValid(t *testing.T) {
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}
	if cfg.HTTP.Addr != ":8600" {
		t.Fatalf("http addr = %q", cfg.HTTP.Addr)
	}
	if cfg.Storage.SegmentSec != 600 || cfg.Storage.RetainDays != 10 {
		t.Fatalf("storage defaults: %+v", cfg.Storage)
	}
	if !filepath.IsAbs(cfg.DataDir) {
		t.Fatalf("data dir not absolute: %q", cfg.DataDir)
	}
	if cfg.Storage.RecordingsDir == "" || cfg.DBPath() == "" {
		t.Fatal("derived paths must be set")
	}
}

func TestFileAndEnvOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	body := "data_dir: " + filepath.ToSlash(dir) + "\nhttp:\n  addr: \":9000\"\nstorage:\n  segment_sec: 300\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KANJIA_HTTP_ADDR", ":9999")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.HTTP.Addr != ":9999" {
		t.Fatalf("env override failed: %q", cfg.HTTP.Addr)
	}
	if cfg.Storage.SegmentSec != 300 {
		t.Fatalf("file value lost: %d", cfg.Storage.SegmentSec)
	}
	if cfg.DataDir != filepath.Clean(dir) {
		t.Fatalf("data dir = %q, want %q", cfg.DataDir, dir)
	}
}

func TestClampsAndValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	body := "data_dir: " + filepath.ToSlash(dir) + "\n" +
		"storage:\n  segment_sec: 5\n  water_percent: 99\n" +
		"motion:\n  threshold: 0.9\n  interval_ms: 1\n" +
		"log:\n  level: TRACE\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("invalid log level must fail")
	}

	body = "data_dir: " + filepath.ToSlash(dir) + "\n" +
		"storage:\n  segment_sec: 5\n  water_percent: 99\n" +
		"motion:\n  threshold: 0.9\n  interval_ms: 1\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Storage.SegmentSec != 60 || cfg.Storage.WaterPercent != 95 {
		t.Fatalf("clamps not applied: %+v", cfg.Storage)
	}
	if cfg.Motion.Threshold != 0.5 || cfg.Motion.IntervalMs != 100 {
		t.Fatalf("motion clamps not applied: %+v", cfg.Motion)
	}
}

func TestSaveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg", "config.yaml")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = dir
	if err := cfg.Save(path); err != nil {
		t.Fatalf("save: %v", err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", st.Mode().Perm())
	}
	again, err := Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if again.DataDir != filepath.Clean(dir) {
		t.Fatalf("data dir = %q", again.DataDir)
	}
}

func TestEnsureDirs(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KANJIA_DATA_DIR", dir)
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	for _, d := range []string{cfg.Storage.RecordingsDir, cfg.Storage.CacheDir, cfg.LogDir(), cfg.ThumbsDir(), cfg.ClipsDir()} {
		if st, err := os.Stat(d); err != nil || !st.IsDir() {
			t.Fatalf("missing dir %s: %v", d, err)
		}
	}
}
