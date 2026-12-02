package runtime

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kanjia/internal/config"
	"kanjia/internal/store"
)

func quietRuntime(t *testing.T, cacheDir string, limitGB int) *Runtime {
	t.Helper()
	cfg := config.Default()
	cfg.Storage.CacheDir = cacheDir
	cfg.Storage.CacheLimitGB = limitGB
	return &Runtime{cfg: cfg, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func writeCacheFile(t *testing.T, dir, name string, size int, age time.Duration) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	mod := time.Now().Add(-age)
	if err := os.Chtimes(p, mod, mod); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPurgeVictimsOldestFirst(t *testing.T) {
	now := time.Now()
	files := []cacheFile{
		{path: "a", size: 10, mod: now.Add(-4 * time.Hour)},
		{path: "b", size: 20, mod: now.Add(-3 * time.Hour)},
		{path: "c", size: 30, mod: now.Add(-2 * time.Hour)},
		{path: "d", size: 40, mod: now.Add(-1 * time.Hour)},
	}
	got := purgeVictims(files, 50, now.Add(-cacheMinAge))
	if len(got) != 3 || got[0].path != "a" || got[1].path != "b" || got[2].path != "c" {
		t.Fatalf("purgeVictims = %+v, want a,b,c", got)
	}
	if len(purgeVictims(files, 0, now)) != 0 {
		t.Error("need=0 must not select anything")
	}
}

func TestPurgeVictimsSkipsFreshFiles(t *testing.T) {
	now := time.Now()
	files := []cacheFile{
		{path: "hot", size: 100, mod: now},                            // being written
		{path: "old", size: 10, mod: now.Add(-24 * time.Hour)},        // fair game
		{path: "warm", size: 10, mod: now.Add(-2 * time.Minute)},      // protect window
	}
	got := purgeVictims(files, 5, now.Add(-cacheMinAge))
	if len(got) != 1 || got[0].path != "old" {
		t.Fatalf("purgeVictims = %+v, want only old", got)
	}
}

func TestCacheUsageAndPurge(t *testing.T) {
	dir := t.TempDir()
	writeCacheFile(t, dir, "hls/cam#1/seg1.m4s", 40, 3*time.Hour)
	writeCacheFile(t, dir, "hls/cam#1/seg2.m4s", 40, 2*time.Hour)
	fresh := writeCacheFile(t, dir, "hls/cam#1/index.m3u8", 20, 0)

	// 1 GB limit: everything fits, so nothing is a candidate.
	r := quietRuntime(t, dir, 1)
	usage, err := r.CacheUsage()
	if err != nil {
		t.Fatal(err)
	}
	if usage.Files != 3 || usage.Bytes != 100 {
		t.Fatalf("usage = %+v, want 3 files / 100 bytes", usage)
	}
	res, err := r.PurgeCache(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Candidates != 0 || res.Removed != 0 {
		t.Fatalf("under-limit purge = %+v, want no work", res)
	}

	// A zero limit means "no cap" and must never delete anything.
	unlimited := quietRuntime(t, dir, 0)
	res, err = unlimited.PurgeCache(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Removed != 0 {
		t.Fatalf("limit 0 removed %d files", res.Removed)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("fresh file disappeared: %v", err)
	}
}

func TestCacheUsageMissingDir(t *testing.T) {
	r := quietRuntime(t, filepath.Join(t.TempDir(), "nope"), 5)
	usage, err := r.CacheUsage()
	if err != nil {
		t.Fatalf("a missing cache dir must not error: %v", err)
	}
	if usage.Files != 0 || usage.Bytes != 0 {
		t.Fatalf("usage = %+v, want empty", usage)
	}
}

func TestShouldNotify(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	ev := store.Event{Type: "person", Score: 0.9}

	cases := []struct {
		name string
		n    config.Notify
		when time.Time
		ev   store.Event
		want bool
	}{
		{"all on", config.Notify{Enabled: true}, now, ev, true},
		{"disabled", config.Notify{Enabled: false}, now, ev, false},
		{"type filtered", config.Notify{Enabled: true, Types: []string{"vehicle"}}, now, ev, false},
		{"score too low", config.Notify{Enabled: true, MinScore: 0.95}, now, ev, false},
		{"quiet hours", config.Notify{Enabled: true, QuietStart: "22:00", QuietEnd: "07:00"},
			time.Date(2026, 12, 1, 23, 30, 0, 0, time.Local), ev, false},
		{"quiet hours outside", config.Notify{Enabled: true, QuietStart: "22:00", QuietEnd: "07:00"},
			time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local), ev, true},
	}
	for _, c := range cases {
		got, reason := shouldNotify(c.ev, c.n, c.when)
		if got != c.want {
			t.Errorf("%s: shouldNotify = %v (%s), want %v", c.name, got, reason, c.want)
		}
		if !got && reason == "" {
			t.Errorf("%s: a suppressed event must carry a reason", c.name)
		}
	}
}

func TestReserveNotifySlot(t *testing.T) {
	r := &Runtime{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	now := time.Now()
	if !r.reserveNotifySlot("cam#1", 60*time.Second, now) {
		t.Fatal("first event must pass")
	}
	if r.reserveNotifySlot("cam#1", 60*time.Second, now.Add(30*time.Second)) {
		t.Fatal("second event inside the cooldown must be dropped")
	}
	if !r.reserveNotifySlot("cam#1", 60*time.Second, now.Add(61*time.Second)) {
		t.Fatal("event after the cooldown must pass")
	}
	if !r.reserveNotifySlot("cam#2", 60*time.Second, now) {
		t.Fatal("cooldown is per lens, a different lens must pass")
	}
	if !r.reserveNotifySlot("cam#3", 0, now) || !r.reserveNotifySlot("cam#3", 0, now) {
		t.Fatal("cooldown 0 must never throttle")
	}
}

func TestPlanExportRejectsBadWindow(t *testing.T) {
	r := quietRuntime(t, t.TempDir(), 0)
	if _, err := r.PlanExport(context.Background(), "cam#1", 5000, 5000); err == nil {
		t.Fatal("an empty window must be rejected before touching the store")
	}
	if _, err := r.PlanExport(context.Background(), "cam#1", 5000, 4000); err == nil {
		t.Fatal("an inverted window must be rejected")
	}
}

func TestWriteConcatListQuotes(t *testing.T) {
	dir := t.TempDir()
	r := quietRuntime(t, dir, 0)
	segs := []store.Segment{
		{Path: "/rec/a b/seg1.mp4"},
		{Path: "/rec/it's/seg2.mp4"},
	}
	list, err := r.writeConcatList(segs)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "file '/rec/a b/seg1.mp4'\n") {
		t.Errorf("list missing plain path: %q", text)
	}
	if !strings.Contains(text, `file '/rec/it'\''s/seg2.mp4'`) {
		t.Errorf("list did not escape the apostrophe: %q", text)
	}
}
