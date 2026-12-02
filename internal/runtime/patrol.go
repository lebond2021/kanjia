package runtime

import (
	"context"
	"fmt"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"kanjia/internal/store"
)

// Storage patrol: what the last N days actually look like 鈥?where the gaps are,
// how much of the window is covered, and whether the index matches the disk.
// It reads only; cleaning is the retention loop's job.

const patrolGapMinMS int64 = 5 * 60 * 1000 // ignore sub-5-minute holes
const patrolKeepGaps = 20                  // largest gaps reported per lens

// PatrolGap is a stretch of the window with no recording.
type PatrolGap struct {
	FromMS  int64 `json:"from_ms"`
	ToMS    int64 `json:"to_ms"`
	Minutes int   `json:"minutes"`
}

// PatrolLens is one camera lens in the report.
type PatrolLens struct {
	LensID    string      `json:"lens_id"`
	Segments  int         `json:"segments"`
	Bytes     int64       `json:"bytes"`
	CoveredMS int64       `json:"covered_ms"`
	GapMS     int64       `json:"gap_ms"`
	Gaps      []PatrolGap `json:"gaps"`
}

// PatrolReport is the whole picture.
type PatrolReport struct {
	FromMS       int64        `json:"from_ms"`
	ToMS         int64        `json:"to_ms"`
	Days         int          `json:"days"`
	Lenses       []PatrolLens `json:"lenses"`
	Segments     int          `json:"segments"`
	Bytes        int64        `json:"bytes"`
	CoveredMS    int64        `json:"covered_ms"`
	CoveragePct  float64      `json:"coverage_pct"`
	OrphanFiles  int          `json:"orphan_files"`  // on disk, not in the index
	MissingFiles int          `json:"missing_files"` // in the index, missing on disk
	ZeroByteFile int          `json:"zero_byte_files"`
	DiskBytes    int64        `json:"disk_bytes"`
	TookMS       int64        `json:"took_ms"`
	AtMS         int64        `json:"at_ms"`
}

// PatrolStorage builds the report. days is clamped to 1..30.
func (r *Runtime) PatrolStorage(ctx context.Context, days int) (PatrolReport, error) {
	started := time.Now()
	if days <= 0 {
		days = 7
	}
	if days > 30 {
		days = 30
	}
	now := time.Now()
	toMS := now.UnixMilli()
	fromMS := now.Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()

	segs, err := r.st.SegmentsBetween(ctx, fromMS, toMS)
	if err != nil {
		return PatrolReport{}, err
	}

	windowMS := toMS - fromMS
	byLens := map[string][]store.Segment{}
	for _, s := range segs {
		byLens[s.LensID] = append(byLens[s.LensID], s)
	}
	rep := PatrolReport{FromMS: fromMS, ToMS: toMS, Days: days, Lenses: make([]PatrolLens, 0, len(byLens))}
	for lens, list := range byLens {
		sort.Slice(list, func(i, j int) bool { return list[i].StartMS < list[j].StartMS })
		row := PatrolLens{LensID: lens, Segments: len(list)}
		cursor := fromMS
		var gapMS int64
		for _, s := range list {
			row.Bytes += s.Bytes
			if s.StartMS > cursor {
				before := len(row.Gaps)
				row.Gaps = appendGap(row.Gaps, cursor, s.StartMS)
				if len(row.Gaps) > before {
					gapMS += s.StartMS - cursor
				}
			}
			if s.EndMS > cursor {
				cursor = s.EndMS
			}
		}
		if cursor < toMS {
			before := len(row.Gaps)
			row.Gaps = appendGap(row.Gaps, cursor, toMS)
			if len(row.Gaps) > before {
				gapMS += toMS - cursor
			}
		}
		row.GapMS = gapMS
		row.CoveredMS = windowMS - row.GapMS
		if row.CoveredMS < 0 {
			row.CoveredMS = 0
		}
		sort.Slice(row.Gaps, func(i, j int) bool {
			return gapLen(row.Gaps[i]) > gapLen(row.Gaps[j])
		})
		if len(row.Gaps) > patrolKeepGaps {
			row.Gaps = row.Gaps[:patrolKeepGaps]
		}
		rep.Lenses = append(rep.Lenses, row)
		rep.Segments += row.Segments
		rep.Bytes += row.Bytes
		rep.CoveredMS += row.CoveredMS
	}
	sort.Slice(rep.Lenses, func(i, j int) bool { return rep.Lenses[i].LensID < rep.Lenses[j].LensID })
	if windowMS > 0 && len(rep.Lenses) > 0 {
		rep.CoveragePct = float64(rep.CoveredMS) / float64(windowMS*int64(len(rep.Lenses))) * 100
	}

	// Disk side: an index row without a file means playback offers a segment
	// that 404s; a file without a row means a recording nobody can play.
	indexed := map[string]bool{}
	all, err := r.st.AllSegments(ctx)
	if err != nil {
		return rep, err
	}
	for _, s := range all {
		indexed[filepath.Clean(s.Path)] = true
	}
	root := r.cfg.Storage.RecordingsDir
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() || filepath.Ext(path) != ".mp4" {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		rep.DiskBytes += info.Size()
		if info.Size() == 0 {
			rep.ZeroByteFile++
		}
		if !indexed[filepath.Clean(path)] {
			rep.OrphanFiles++
		}
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, fs.ErrNotExist) {
		return rep, fmt.Errorf("patrol: walk recordings: %w", walkErr)
	}
	for p := range indexed {
		if _, serr := os.Stat(p); errors.Is(serr, fs.ErrNotExist) {
			rep.MissingFiles++
		}
	}
	rep.TookMS = time.Since(started).Milliseconds()
	rep.AtMS = time.Now().UnixMilli()
	return rep, nil
}

func appendGap(gaps []PatrolGap, from, to int64) []PatrolGap {
	if to-from < patrolGapMinMS {
		return gaps
	}
	return append(gaps, PatrolGap{FromMS: from, ToMS: to, Minutes: int((to - from) / 60000)})
}

func gapLen(g PatrolGap) int64 { return g.ToMS - g.FromMS }

