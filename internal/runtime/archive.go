package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"kanjia/internal/store"
)

// ArchiveReport is what one archiving pass did. It is returned to the UI when
// the sweep is triggered by hand and logged when the hourly timer runs it.
type ArchiveReport struct {
	Dir        string `json:"dir"`
	AtMS       int64  `json:"at_ms"`
	Candidates int    `json:"candidates"`
	Copied     int    `json:"copied"`
	Moved      int    `json:"moved"`
	Present    int    `json:"present"`
	Failed     int    `json:"failed"`
	Bytes      int64  `json:"bytes"`
	Skipped    string `json:"skipped,omitempty"`
}

// archiveBatch bounds how many segments one pass touches, so a first run on a
// full disk does not turn into a half-hour of copying.
const archiveBatch = 200

// ErrArchiveOff means the pass was asked for while archiving is not configured.
// It is a caller mistake, not a server fault, so the HTTP layer answers 400.
var ErrArchiveOff = errors.New("archiving is not enabled")

// ArchiveNow copies (or moves) every segment that is old enough to leave the
// recording disk. Concurrent calls are refused rather than queued: two sweeps
// copying the same files would only fight over the same .tmp names.
func (r *Runtime) ArchiveNow(ctx context.Context) (ArchiveReport, error) {
	rep := ArchiveReport{Dir: r.cfg.Storage.ArchiveDir, AtMS: time.Now().UnixMilli()}
	if !r.archiveBusy.CompareAndSwap(false, true) {
		return rep, errors.New("an archive pass is already running")
	}
	defer r.archiveBusy.Store(false)

	if rep.Dir == "" {
		rep.Skipped = "archive_dir 未配置"
		return rep, fmt.Errorf("%w: archive_dir 未配置", ErrArchiveOff)
	}
	days := r.cfg.Storage.ArchiveAfterDays
	if days <= 0 {
		rep.Skipped = "archive_after_days 为 0"
		return rep, fmt.Errorf("%w: archive_after_days 为 0", ErrArchiveOff)
	}
	if err := os.MkdirAll(rep.Dir, 0o755); err != nil {
		return rep, fmt.Errorf("创建归档目录失败: %w", err)
	}

	cut := time.Now().Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
	segs, err := r.st.SegmentsToArchive(ctx, cut, archiveBatch)
	if err != nil {
		return rep, err
	}
	rep.Candidates = len(segs)
	for _, seg := range segs {
		if ctx.Err() != nil {
			return rep, ctx.Err()
		}
		done, n, err := r.archiveSegment(ctx, seg)
		if err != nil {
			rep.Failed++
			r.log.Warn("archive failed", "path", seg.Path, "err", err)
			continue
		}
		rep.Bytes += n
		if done {
			rep.Copied++
			if r.cfg.Storage.ArchiveMove {
				rep.Moved++
			}
		} else {
			rep.Present++
		}
	}
	if rep.Candidates > 0 {
		r.log.Info("archive pass", "candidates", rep.Candidates, "copied", rep.Copied,
			"present", rep.Present, "failed", rep.Failed, "mb", rep.Bytes>>20)
	}
	return rep, nil
}

// archiveSegment copies one file and records the outcome. done=false means the
// copy was already there (size matched), so nothing was transferred.
func (r *Runtime) archiveSegment(ctx context.Context, seg store.Segment) (bool, int64, error) {
	rel, err := filepath.Rel(r.cfg.Storage.RecordingsDir, seg.Path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false, 0, fmt.Errorf("segment lives outside recordings_dir: %s", seg.Path)
	}
	dest := filepath.Join(r.cfg.Storage.ArchiveDir, rel)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return false, 0, err
	}

	copied := int64(0)
	if st, err := os.Stat(dest); err == nil && seg.Bytes > 0 && st.Size() == seg.Bytes {
		// A previous pass died after the rename but before the DB update.
	} else {
		n, err := copyFile(ctx, seg.Path, dest)
		if err != nil {
			return false, 0, err
		}
		copied = n
	}

	now := time.Now().UnixMilli()
	if r.cfg.Storage.ArchiveMove {
		if err := r.st.MoveSegmentPath(ctx, seg.ID, dest, now); err != nil {
			return copied > 0, copied, err
		}
		if err := os.Remove(seg.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			r.log.Warn("archive: local removal failed", "path", seg.Path, "err", err)
		}
		return copied > 0, copied, nil
	}
	return copied > 0, copied, r.st.MarkSegmentArchived(ctx, seg.ID, now)
}

// copyFile writes through a .tmp sibling and renames, so a crash never leaves a
// half file with the real name (the next pass would trust its size).
func copyFile(ctx context.Context, src, dst string) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, &ctxReader{ctx: ctx, r: in})
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return 0, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return 0, err
	}
	return n, nil
}

// ctxReader aborts a long copy when the process is shutting down.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// archiveLoopTick runs the hourly sweep, skipping entirely when archiving is off.
func (r *Runtime) archiveLoopTick(ctx context.Context) {
	if r.cfg.Storage.ArchiveDir == "" || r.cfg.Storage.ArchiveAfterDays <= 0 {
		return
	}
	actx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	if _, err := r.ArchiveNow(actx); err != nil {
		r.log.Warn("archive pass failed", "err", err)
	}
}
