package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"kanjia/internal/store"
)

// exportMaxSegments caps one export. A day of 5-minute segments is ~288 files;
// beyond this the concat list and the ffmpeg session get slow enough that the
// UI's "preparing" state stops being honest.
const exportMaxSegments = 600

// ErrExportEmpty means the requested window has no recordings.
var ErrExportEmpty = errors.New("这个时间段没有录像")

// ExportGap is a hole in the recording inside the requested window.
type ExportGap struct {
	FromMS int64 `json:"from_ms"`
	ToMS   int64 `json:"to_ms"`
}

// ExportPlan is what the UI shows before offering the download: how much will
// be exported, and where the holes are. Export is segment-aligned, so a window
// that starts mid-segment pulls in the whole segment.
type ExportPlan struct {
	Lens       string      `json:"lens"`
	FromMS     int64       `json:"from_ms"`
	ToMS       int64       `json:"to_ms"`
	Segments   int         `json:"segments"`
	Bytes      int64       `json:"bytes"`
	DurationMS int64       `json:"duration_ms"`
	Gaps       []ExportGap `json:"gaps"`
	Truncated  bool        `json:"truncated"`
}

// PlanExport resolves the window against the segment table without touching the
// media files.
func (r *Runtime) PlanExport(ctx context.Context, lens string, from, to int64) (ExportPlan, error) {
	plan := ExportPlan{Lens: lens, FromMS: from, ToMS: to, Gaps: []ExportGap{}}
	if to <= from {
		return plan, fmt.Errorf("结束时间必须晚于开始时间")
	}
	segs, err := r.exportSegments(ctx, lens, from, to)
	if err != nil {
		return plan, err
	}
	plan.Segments = len(segs)
	if len(segs) == 0 {
		return plan, ErrExportEmpty
	}
	sort.Slice(segs, func(i, j int) bool { return segs[i].StartMS < segs[j].StartMS })
	var prevEnd int64
	for i, s := range segs {
		plan.Bytes += s.Bytes
		if i > 0 && s.StartMS-prevEnd > 1000 {
			plan.Gaps = append(plan.Gaps, ExportGap{FromMS: prevEnd, ToMS: s.StartMS})
		}
		if s.EndMS > prevEnd {
			prevEnd = s.EndMS
		}
	}
	plan.DurationMS = prevEnd - segs[0].StartMS
	return plan, nil
}

func (r *Runtime) exportSegments(ctx context.Context, lens string, from, to int64) ([]store.Segment, error) {
	segs, err := r.st.ListSegments(ctx, store.SegmentRange{
		LensID: lens, FromMS: from, ToMS: to, Limit: exportMaxSegments + 1,
	})
	if err != nil {
		return nil, err
	}
	return segs, nil
}

// ExportMP4 concatenates the segments of a window into one fragmented MP4 and
// streams it to w. Stream copy only: the recorder already wrote H.265 that the
// player can decode, and re-encoding an hour of 4K would take longer than the
// export is worth.
func (r *Runtime) ExportMP4(ctx context.Context, lens string, from, to int64, w io.Writer) (ExportPlan, error) {
	plan, err := r.PlanExport(ctx, lens, from, to)
	if err != nil {
		return plan, err
	}
	segs, err := r.exportSegments(ctx, lens, from, to)
	if err != nil {
		return plan, err
	}
	sort.Slice(segs, func(i, j int) bool { return segs[i].StartMS < segs[j].StartMS })
	if len(segs) > exportMaxSegments {
		segs = segs[:exportMaxSegments]
		plan.Truncated = true
	}

	list, err := r.writeConcatList(segs)
	if err != nil {
		return plan, err
	}
	defer os.Remove(list)

	args := []string{
		"-hide_banner", "-loglevel", "error",
		"-f", "concat", "-safe", "0", "-i", list,
		"-c", "copy",
		"-movflags", "+frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4", "pipe:1",
	}
	cmd := exec.CommandContext(ctx, r.cfg.FFmpegPath(), args...)
	cmd.Stdout = w
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return plan, ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return plan, fmt.Errorf("导出失败：%s", msg)
	}
	return plan, nil
}

// writeConcatList writes the ffmpeg concat manifest. Paths are single-quoted and
// inner quotes escaped, because lens ids and recording directories may contain
// apostrophes.
func (r *Runtime) writeConcatList(segs []store.Segment) (string, error) {
	dir := filepath.Join(r.cfg.Storage.CacheDir, "export")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := filepath.Join(dir, "list-"+strconv.FormatInt(time.Now().UnixNano(), 36)+".txt")
	var b strings.Builder
	for _, s := range segs {
		p := strings.ReplaceAll(s.Path, "'", `'\''`)
		fmt.Fprintf(&b, "file '%s'\n", p)
	}
	if err := os.WriteFile(name, []byte(b.String()), 0o644); err != nil {
		return "", err
	}
	return name, nil
}
