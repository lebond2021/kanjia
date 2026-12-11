// Command kjcover reports recording coverage for a camera lens over a time
// window: how much of it has video, where the holes are, and what each hole can
// be blamed on.
//
// It opens the database read-only, so it is safe to run against a live system.
// With -probe it also asks ffprobe for each file's duration, which separates
// "there is an index row" from "there is a playable recording".
//
//	kjcover -db /data/data/kanjia.db -lens 14e50f073c83a0d2#1 -hours 24
//	kjcover -db ... -from 2026-12-10T00:00:00Z -to 2026-12-10T06:00:00Z -probe -json
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"kanjia/internal/coverage"
)

func main() {
	var (
		dbPath  = flag.String("db", "", "path to kanjia.db (opened read-only)")
		lens    = flag.String("lens", "", "lens id, e.g. 14e50f073c83a0d2#1 (empty = every lens)")
		fromStr = flag.String("from", "", "window start: RFC3339 or unix seconds/ms")
		toStr   = flag.String("to", "", "window end (default: now)")
		hours   = flag.Int("hours", 24, "window length when -from is not given")
		asJSON  = flag.Bool("json", false, "print JSON instead of a table")
		probe   = flag.Bool("probe", false, "run ffprobe on every segment to measure playable time")
		ffprobe = flag.String("ffprobe", "ffprobe", "ffprobe binary used by -probe")
		minGap  = flag.Int64("min-gap-ms", 2000, "holes shorter than this are reported as short")
		// -snapshot-at is the moment the database file was copied. Without it a
		// copy taken at 10:24 and read with -to now will report the last few
		// minutes as an outage that never happened.
		snapshotAt = flag.String("snapshot-at", "", "when the database copy was taken (RFC3339 or unix); the window after it is reported as unknown")
		// -restart-at takes the service restart times so their holes are not
		// blamed on the cameras. Comma separated, same formats as -from.
		restartAt = flag.String("restart-at", "", "service restart times, comma separated (RFC3339 or unix)")
	)
	flag.Parse()

	if *dbPath == "" {
		fail(" -db is required")
	}
	toMS := time.Now().UnixMilli()
	if *toStr != "" {
		v, err := coverage.ParseWindow(*toStr)
		if err != nil {
			fail("%v", err)
		}
		toMS = v
	}
	fromMS := toMS - int64(*hours)*3600*1000
	if *fromStr != "" {
		v, err := coverage.ParseWindow(*fromStr)
		if err != nil {
			fail("%v", err)
		}
		fromMS = v
	}
	if fromMS >= toMS {
		fail("the window is empty: from=%d to=%d", fromMS, toMS)
	}
	opt := coverage.Options{MinGapMS: *minGap}
	if *snapshotAt != "" {
		v, err := coverage.ParseWindow(*snapshotAt)
		if err != nil {
			fail("-snapshot-at: %v", err)
		}
		opt.SnapshotMS = v
	}
	if *restartAt != "" {
		for _, part := range strings.Split(*restartAt, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			v, err := coverage.ParseWindow(part)
			if err != nil {
				fail("-restart-at %q: %v", part, err)
			}
			opt.Restarts = append(opt.Restarts, v)
		}
	}

	db, err := openReadOnly(*dbPath)
	if err != nil {
		fail("%v", err)
	}
	defer db.Close()

	reports, paths, err := analyze(context.Background(), db, *lens, fromMS, toMS, opt)
	if err != nil {
		fail("%v", err)
	}
	if *probe {
		for i := range reports {
			var sum float64
			bad := 0
			for _, p := range paths[reports[i].LensID] {
				if d, ok := probeOne(context.Background(), *ffprobe, p); ok {
					sum += d
				} else {
					bad++
				}
			}
			reports[i].ProbedS = sum
			reports[i].Unplayable = bad
		}
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"from_ms": fromMS, "to_ms": toMS, "lenses": reports})
		return
	}
	printTable(reports)
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "kjcover: "+format+"\n", args...)
	os.Exit(2)
}

// openReadOnly never migrates: a diagnostic must not change the database it is
// inspecting, and it has to work while the service is running.
func openReadOnly(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(abs); err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	dsn := "file:" + filepath.ToSlash(abs) + "?mode=ro&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s: %w", abs, err)
	}
	return db, nil
}

type row struct {
	lens   string
	start  int64
	end    int64
	path   string
	err    string
	closed int
}

func analyze(ctx context.Context, db *sql.DB, lens string, fromMS, toMS int64, opt coverage.Options) ([]coverage.Report, map[string][]string, error) {
	q := `SELECT lens_id, start_ms, end_ms, path, COALESCE(error,''), COALESCE(closed,0) FROM segments
	      WHERE start_ms < ? AND end_ms > ?`
	args := []any{toMS, fromMS}
	if lens != "" {
		q += ` AND lens_id = ?`
		args = append(args, lens)
	}
	q += ` ORDER BY lens_id, start_ms`

	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("segments: %w", err)
	}
	defer rows.Close()

	byLens := map[string][]coverage.Segment{}
	paths := map[string][]string{}
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.lens, &r.start, &r.end, &r.path, &r.err, &r.closed); err != nil {
			return nil, nil, err
		}
		byLens[r.lens] = append(byLens[r.lens], coverage.Segment{
			StartMS: r.start, EndMS: r.end, Path: r.path, Error: r.err, Closed: r.closed != 0,
		})
		paths[r.lens] = append(paths[r.lens], r.path)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	events, err := loadEvents(ctx, db, lens, fromMS, toMS)
	if err != nil {
		return nil, nil, err
	}

	ids := make([]string, 0, len(byLens))
	for id := range byLens {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]coverage.Report, 0, len(ids))
	for _, id := range ids {
		rep := coverage.Analyze(id, fromMS, toMS, byLens[id], events[id], opt)
		out = append(out, rep)
	}
	return out, paths, nil
}

func loadEvents(ctx context.Context, db *sql.DB, lens string, fromMS, toMS int64) (map[string][]coverage.Interval, error) {
	q := `SELECT lens_id, start_ms, end_ms FROM events
	      WHERE start_ms < ? AND end_ms > ? AND end_ms > start_ms`
	args := []any{toMS, fromMS}
	if lens != "" {
		q += ` AND lens_id = ?`
		args = append(args, lens)
	}
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("events: %w", err)
	}
	defer rows.Close()
	out := map[string][]coverage.Interval{}
	for rows.Next() {
		var id string
		var a, b int64
		if err := rows.Scan(&id, &a, &b); err != nil {
			return nil, err
		}
		out[id] = append(out[id], coverage.Interval{StartMS: a, EndMS: b})
	}
	return out, rows.Err()
}

// probeOne asks ffprobe for the container duration. A file that ffprobe cannot
// read is counted as unplayable rather than silently skipped.
func probeOne(ctx context.Context, ffprobe, path string) (float64, bool) {
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(c, ffprobe, "-v", "error",
		"-show_entries", "format=duration", "-of", "csv=p=0", path).Output()
	if err != nil {
		return 0, false
	}
	d, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil || d <= 0 {
		return 0, false
	}
	return d, true
}

func printTable(reports []coverage.Report) {
	if len(reports) == 0 {
		fmt.Println("no segments in this window")
		return
	}
	for _, r := range reports {
		fmt.Printf("%s  %s → %s\n", r.LensID,
			time.UnixMilli(r.FromMS).Format("2006-01-02 15:04:05"),
			time.UnixMilli(r.ToMS).Format("15:04:05"))
		fmt.Printf("  window %.0fs  indexed %.0fs (%.1f%% of %.0fs judged)  gaps %d (%.0fs, longest %.0fs)  segments %d  write_errors %d\n",
			r.WindowS, r.IndexedS, r.Coverage*100, r.JudgedS, len(r.Gaps), r.GapS, r.LongestS, r.Segments, r.WriteErrors)
		if r.UnknownS > 0 {
			fmt.Printf("  unknown %.0fs after the snapshot (not counted as a gap)\n", r.UnknownS)
		}
		if r.OpenSegmentMS > 0 {
			fmt.Printf("  open segment since %s, %.0fs indexed so far (provisional)\n",
				time.UnixMilli(r.OpenSegmentMS).Format("01-02 15:04:05"), r.OpenS)
		}
		if r.ProbedS > 0 || r.Unplayable > 0 {
			fmt.Printf("  probed %.0fs  unplayable %d\n", r.ProbedS, r.Unplayable)
		}
		for _, g := range r.Gaps {
			if g.Reason == "short" {
				continue
			}
			fmt.Printf("  gap %s +%.0fs  %s\n",
				time.UnixMilli(g.StartMS).Format("01-02 15:04:05"), g.Seconds, g.Reason)
		}
	}
}
