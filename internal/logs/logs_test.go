package logs

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func entry(level, msg string, at time.Time) Entry {
	return Entry{Time: at, Level: level, Msg: msg}
}

func TestRingKeepsTheNewest(t *testing.T) {
	s, err := New(Options{Buffer: 3})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local)
	for i, m := range []string{"one", "two", "three", "four", "five"} {
		s.Add(entry("INFO", m, now.Add(time.Duration(i)*time.Second)))
	}
	got := s.Snapshot(slog.LevelDebug, 10, "")
	if len(got) != 3 {
		t.Fatalf("want 3 entries, got %d", len(got))
	}
	if got[0].Msg != "five" || got[1].Msg != "four" || got[2].Msg != "three" {
		t.Fatalf("want newest first (five, four, three), got %v", []string{got[0].Msg, got[1].Msg, got[2].Msg})
	}
}

func TestSnapshotFiltersByLevelAndText(t *testing.T) {
	s, _ := New(Options{Buffer: 10})
	now := time.Now()
	s.Add(entry("INFO", "camera started", now))
	s.Add(entry("WARN", "upstream ended", now))
	s.Add(Entry{Time: now, Level: "ERROR", Msg: "http failed", Fields: map[string]string{"path": "/api/detections"}})

	if got := s.Snapshot(slog.LevelWarn, 10, ""); len(got) != 2 {
		t.Fatalf("warn and above: want 2, got %d", len(got))
	}
	if got := s.Snapshot(slog.LevelError, 10, ""); len(got) != 1 || got[0].Msg != "http failed" {
		t.Fatalf("error only: got %v", got)
	}
	if got := s.Snapshot(slog.LevelDebug, 10, "detections"); len(got) != 1 || got[0].Msg != "http failed" {
		t.Fatalf("field match: got %v", got)
	}
	if got := s.Snapshot(slog.LevelDebug, 1, ""); len(got) != 1 {
		t.Fatalf("limit: got %d", len(got))
	}
}

func TestHandlerForwardsFieldsAndStillWritesThrough(t *testing.T) {
	s, _ := New(Options{Buffer: 10})
	var seen []string
	next := &recorder{seen: &seen}
	log := slog.New(NewHandler(next, s)).With("camera", "yard").WithGroup("hub")

	log.Warn("upstream ended", "attempt", 3)

	if len(seen) != 1 || seen[0] != "upstream ended" {
		t.Fatalf("wrapped handler did not run: %v", seen)
	}
	got := s.Snapshot(slog.LevelDebug, 10, "")
	if len(got) != 1 {
		t.Fatalf("want 1 entry, got %d", len(got))
	}
	if got[0].Level != "WARN" || got[0].Msg != "upstream ended" {
		t.Fatalf("bad entry: %+v", got[0])
	}
	if got[0].Fields["camera"] != "yard" {
		t.Fatalf("with-attr lost: %+v", got[0].Fields)
	}
	if got[0].Fields["hub.attempt"] != "3" {
		t.Fatalf("group not applied: %+v", got[0].Fields)
	}
}

func TestFilePerDayAndPrune(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "kanjia-2020-01-01.log")
	if err := os.WriteFile(old, []byte("ancient\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 23, 59, 0, 0, time.Local)
	s, err := New(Options{Dir: dir, KeepDays: 3, Buffer: 10, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old file should have been pruned, stat err = %v", err)
	}

	s.Add(Entry{Time: now, Level: "WARN", Msg: "late line", Fields: map[string]string{"path": "/api/x"}})
	s.Add(Entry{Time: now.Add(2 * time.Minute), Level: "ERROR", Msg: "next day"})

	day1, err := os.ReadFile(filepath.Join(dir, "kanjia-2026-12-04.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(day1), "WARN late line path=/api/x") {
		t.Fatalf("first file: %q", day1)
	}
	day2, err := os.ReadFile(filepath.Join(dir, "kanjia-2026-12-05.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(day2), "ERROR next day") {
		t.Fatalf("second file: %q", day2)
	}
	if got := s.Dir(); got != dir {
		t.Fatalf("Dir() = %q", got)
	}
}

func TestNoFileWhenKeepDaysIsZero(t *testing.T) {
	dir := t.TempDir()
	s, err := New(Options{Dir: dir, KeepDays: 0, Buffer: 5})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Add(entry("ERROR", "should stay in memory", time.Now()))
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 0 {
		t.Fatalf("expected no files, got %d", len(ents))
	}
	if got := s.Snapshot(slog.LevelError, 5, ""); len(got) != 1 {
		t.Fatalf("ring should still work, got %d", len(got))
	}
}

func TestCountsPerLevel(t *testing.T) {
	s, _ := New(Options{Buffer: 10})
	now := time.Now()
	s.Add(entry("INFO", "a", now))
	s.Add(entry("WARN", "b", now))
	s.Add(entry("WARN", "c", now))
	c := s.Counts()
	if c["info"] != 1 || c["warn"] != 2 {
		t.Fatalf("counts = %v", c)
	}
}

// recorder is a minimal slog.Handler that remembers messages.
type recorder struct{ seen *[]string }

func (r *recorder) Enabled(context.Context, slog.Level) bool { return true }
func (r *recorder) Handle(_ context.Context, rec slog.Record) error {
	*r.seen = append(*r.seen, rec.Message)
	return nil
}
func (r *recorder) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r *recorder) WithGroup(string) slog.Handler      { return r }
