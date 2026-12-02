package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"kanjia/internal/store"
)

// ReconcileReport describes one pass over the recordings tree.
type ReconcileReport struct {
	Scanned      int      `json:"scanned"`
	Indexed      int      `json:"indexed"`
	DeletedRows  int      `json:"deleted_rows"`
	Skipped      int      `json:"skipped"`
	Bytes        int64    `json:"bytes"`
	DeletedClips int      `json:"deleted_clips"`
	ClearedClips int      `json:"cleared_clips"`
	Errors       []string `json:"errors,omitempty"`
	DryRun       bool     `json:"dry_run"`
	TookMS       int64    `json:"took_ms"`
	AtMS         int64    `json:"at_ms"`
}

// reconcileMu keeps the hourly sweep and a manual "reconcile now" from walking
// the same tree at once.
var reconcileMu sync.Mutex

// ReconcileRecordings compares the recordings tree with the segment index.
//
// The recorder writes a file first and indexes it second; when the INSERT hits
// SQLITE_BUSY the file stays on disk but invisible to playback, and retention
// (which deletes by row) never reclaims it. This sweep adopts those files and
// drops rows whose file is gone.
func (r *Runtime) ReconcileRecordings(ctx context.Context, dryRun bool) (ReconcileReport, error) {
	unlock, err := r.lockDisk()
	if err != nil {
		return ReconcileReport{DryRun: dryRun}, err
	}
	defer unlock()

	reconcileMu.Lock()
	defer reconcileMu.Unlock()

	started := time.Now()
	rep := ReconcileReport{DryRun: dryRun}
	root := r.cfg.Storage.RecordingsDir
	if root == "" {
		return rep, fmt.Errorf("reconcile: recordings dir is empty")
	}

	rows, err := r.st.AllSegments(ctx)
	if err != nil {
		return rep, err
	}
	known := make(map[string]store.Segment, len(rows))
	for _, s := range rows {
		known[s.Path] = s
	}

	now := time.Now()
	seen := make(map[string]bool, len(rows))
	walkErr := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			rep.Errors = append(rep.Errors, err.Error())
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".mp4") {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		seen[path] = true
		rep.Scanned++

		if _, ok := known[path]; ok {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			rep.Skipped++
			return nil
		}
		// The recorder is still appending to fresh files.
		if info.Size() == 0 || now.Sub(info.ModTime()) < 90*time.Second {
			rep.Skipped++
			return nil
		}
		lensID, startMS, ok := parseRecordingPath(root, path)
		if !ok {
			rep.Skipped++
			rep.Errors = append(rep.Errors, "unrecognised path: "+path)
			return nil
		}
		dur, codec, w, h := probeRecording(ctx, path)
		if dur <= 0 {
			// Crash-interrupted files have no moov; fall back to the file's
			// mtime so they still get an interval instead of a zero-length row.
			dur = info.ModTime().Sub(time.UnixMilli(startMS))
			if dur <= 0 {
				dur = time.Second
			}
		}
		if dryRun {
			rep.Indexed++
			rep.Bytes += info.Size()
			return nil
		}
		seg := store.Segment{
			LensID:    lensID,
			Path:      path,
			StartMS:   startMS,
			EndMS:     startMS + dur.Milliseconds(),
			Bytes:     info.Size(),
			Codec:     codec,
			Width:     w,
			Height:    h,
			Closed:    true,
			CreatedAt: startMS,
		}
		if _, err := r.st.InsertSegment(ctx, seg); err != nil {
			rep.Skipped++
			rep.Errors = append(rep.Errors, fmt.Sprintf("index %s: %v", path, err))
			return nil
		}
		rep.Indexed++
		rep.Bytes += info.Size()
		return nil
	})
	if walkErr != nil && walkErr != context.Canceled {
		return rep, walkErr
	}

	for _, s := range rows {
		if seen[s.Path] {
			continue
		}
		if _, err := os.Stat(s.Path); err == nil {
			continue
		}
		rep.DeletedRows++
		if dryRun {
			continue
		}
		if _, err := r.st.DeleteSegment(ctx, s.ID); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("drop row %d: %v", s.ID, err))
		}
	}

	r.reconcileClips(ctx, &rep, dryRun)

	rep.TookMS = time.Since(started).Milliseconds()
	rep.AtMS = started.UnixMilli()
	// A dry run must not overwrite the last applied sweep the UI reports.
	if !dryRun {
		r.reconcileStateMu.Lock()
		r.lastReconcile = &rep
		r.reconcileStateMu.Unlock()
		// Persist the summary so the settings page still shows it after a
		// restart; the sweep itself is cheap but the evidence is not.
		if b, err := json.Marshal(rep); err == nil {
			if err := r.st.SetSetting(ctx, "reconcile.last", string(b)); err != nil {
				r.log.Warn("store reconcile summary failed", "err", err)
			}
		}
	}
	if !dryRun && (rep.Indexed > 0 || rep.DeletedRows > 0) {
		r.log.Info("recordings reconciled",
			"indexed", rep.Indexed, "deleted_rows", rep.DeletedRows,
			"scanned", rep.Scanned, "bytes", rep.Bytes, "ms", rep.TookMS)
	}
	return rep, nil
}

// LastReconcile returns the most recent sweep, if any.
func (r *Runtime) LastReconcile() *ReconcileReport {
	r.reconcileStateMu.Lock()
	defer r.reconcileStateMu.Unlock()
	if r.lastReconcile == nil {
		// First call after a restart: fall back to the stored summary.
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if raw, ok, err := r.st.Setting(ctx, "reconcile.last"); err == nil && ok && raw != "" {
			var rep ReconcileReport
			if json.Unmarshal([]byte(raw), &rep) == nil {
				r.lastReconcile = &rep
			}
		}
	}
	if r.lastReconcile == nil {
		return nil
	}
	cp := *r.lastReconcile
	return &cp
}

// reconcileClips deletes clip files no event points at and forgets clip paths
// whose file disappeared. Clip extraction is best-effort: a crash between
// writing the file and updating the row leaves one side dangling.
func (r *Runtime) reconcileClips(ctx context.Context, rep *ReconcileReport, dryRun bool) {
	dir := r.cfg.ClipsDir()
	if dir == "" {
		return
	}
	refs, err := r.st.EventsWithClips(ctx)
	if err != nil {
		rep.Errors = append(rep.Errors, err.Error())
		return
	}
	referenced := make(map[string]bool, len(refs))
	for _, p := range refs {
		referenced[p] = true
	}

	now := time.Now()
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".mp4") {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if referenced[path] {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || now.Sub(info.ModTime()) < 10*time.Minute {
			return nil
		}
		rep.DeletedClips++
		if dryRun {
			return nil
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			rep.Errors = append(rep.Errors, fmt.Sprintf("remove clip %s: %v", path, err))
		}
		return nil
	})

	for id, p := range refs {
		if _, err := os.Stat(p); err == nil {
			continue
		}
		rep.ClearedClips++
		if dryRun {
			continue
		}
		if err := r.st.ClearEventClip(ctx, id); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("clear clip %d: %v", id, err))
		}
	}
}

// parseRecordingPath turns <root>/<cam>/<lens>/<YYYYMMDD>/<HHMMSS>.mp4 into a
// lens id and the segment start.
func parseRecordingPath(root, path string) (string, int64, bool) {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return "", 0, false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) != 4 {
		return "", 0, false
	}
	cam, lens, day, name := parts[0], parts[1], parts[2], parts[3]
	if cam == "" || lens == "" {
		return "", 0, false
	}
	clock := strings.TrimSuffix(name, ".mp4")
	if len(day) != 8 || len(clock) != 6 {
		return "", 0, false
	}
	ts, err := time.ParseInLocation("20060102 150405", day+" "+clock, time.Local)
	if err != nil {
		return "", 0, false
	}
	return cam + "#" + lens, ts.UnixMilli(), true
}

// probeRecording asks ffprobe for the duration and codec. A failure is not
// fatal: the caller falls back to the file's mtime.
func probeRecording(ctx context.Context, path string) (time.Duration, string, int, int) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "ffprobe",
		"-v", "error",
		"-show_entries", "format=duration:stream=codec_name,width,height",
		"-of", "json", path).Output()
	if err != nil {
		return 0, "", 0, 0
	}
	var probe struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			Codec  string `json:"codec_name"`
			Width  int    `json:"width"`
			Height int    `json:"height"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &probe); err != nil {
		return 0, "", 0, 0
	}
	secs, _ := strconv.ParseFloat(probe.Format.Duration, 64)
	codec := ""
	w, h := 0, 0
	if len(probe.Streams) > 0 {
		codec = probe.Streams[0].Codec
		w, h = probe.Streams[0].Width, probe.Streams[0].Height
	}
	return time.Duration(secs * float64(time.Second)), codec, w, h
}
