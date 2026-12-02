package runtime

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// cacheMinAge protects whatever is being written or played right now. The HLS
// sessions append to their own m3u8/segment pair every couple of seconds, and a
// transcode in flight is still growing, so anything touched within this window
// is off limits even when the cache is over its limit.
const cacheMinAge = 10 * time.Minute

// CacheUsage is the read-only view the settings page shows under "录像与存储".
type CacheUsage struct {
	Path       string `json:"path"`
	Files      int    `json:"files"`
	Bytes      int64  `json:"bytes"`
	LimitBytes int64  `json:"limit_bytes"`
	OldestMS   int64  `json:"oldest_ms"`
	NewestMS   int64  `json:"newest_ms"`
}

// CachePurge reports what a sweep did, or would do when DryRun is set.
type CachePurge struct {
	DryRun         bool  `json:"dry_run"`
	Scanned        int   `json:"scanned"`
	Candidates     int   `json:"candidates"`
	CandidateBytes int64 `json:"candidate_bytes"`
	Removed        int   `json:"removed"`
	RemovedBytes   int64 `json:"removed_bytes"`
}

type cacheFile struct {
	path string
	size int64
	mod  time.Time
}

// scanCache lists every regular file under the cache directory.
func (r *Runtime) scanCache() ([]cacheFile, CacheUsage, error) {
	dir := r.cfg.Storage.CacheDir
	usage := CacheUsage{Path: dir, LimitBytes: int64(r.cfg.Storage.CacheLimitGB) * 1_000_000_000}
	if dir == "" {
		return nil, usage, errors.New("runtime: cache dir is not configured")
	}
	var files []cacheFile
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		files = append(files, cacheFile{path: p, size: info.Size(), mod: info.ModTime()})
		usage.Files++
		usage.Bytes += info.Size()
		ms := info.ModTime().UnixMilli()
		if usage.OldestMS == 0 || ms < usage.OldestMS {
			usage.OldestMS = ms
		}
		if ms > usage.NewestMS {
			usage.NewestMS = ms
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, usage, nil
	}
	return files, usage, err
}

// CacheUsage reports the cache footprint without touching anything.
func (r *Runtime) CacheUsage() (CacheUsage, error) {
	_, usage, err := r.scanCache()
	return usage, err
}

// PurgeCache deletes the oldest cache files until the footprint drops under 90%
// of the configured limit. 90% rather than 100% so a full cache does not trigger
// a sweep on every hourly tick. Returns without deleting when the limit is 0,
// which means "no cap" in the config.
func (r *Runtime) PurgeCache(ctx context.Context, dryRun bool) (CachePurge, error) {
	files, usage, err := r.scanCache()
	res := CachePurge{DryRun: dryRun}
	if err != nil {
		return res, err
	}
	res.Scanned = len(files)
	if usage.LimitBytes <= 0 || usage.Bytes <= usage.LimitBytes {
		return res, nil
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })

	cutoff := time.Now().Add(-cacheMinAge)
	need := usage.Bytes - usage.LimitBytes*9/10
	victims := purgeVictims(files, need, cutoff)
	res.Candidates = len(victims)
	for _, f := range victims {
		res.CandidateBytes += f.size
	}
	if dryRun {
		return res, nil
	}
	for _, f := range victims {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if err := os.Remove(f.path); err != nil {
			r.log.Warn("cache: remove failed", "path", f.path, "err", err)
			continue
		}
		res.Removed++
		res.RemovedBytes += f.size
	}
	return res, nil
}

// purgeVictims picks the oldest files that together free at least need bytes.
// Files touched inside the protect window are skipped: an HLS playlist or a
// transcode in flight would break mid-stream if its file vanished.
func purgeVictims(files []cacheFile, need int64, cutoff time.Time) []cacheFile {
	if need <= 0 {
		return nil
	}
	var out []cacheFile
	var got int64
	for _, f := range files {
		if got >= need {
			break
		}
		if f.mod.After(cutoff) {
			continue
		}
		out = append(out, f)
		got += f.size
	}
	return out
}

// sweepCache is the periodic call from the retention loop. It is a no-op when
// the cache is under its limit or the limit is disabled.
func (r *Runtime) sweepCache(ctx context.Context) {
	if r.cfg.Storage.CacheLimitGB <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	res, err := r.PurgeCache(ctx, false)
	if err != nil {
		r.log.Warn("cache: sweep failed", "err", err)
		return
	}
	if res.Removed > 0 {
		r.log.Info("cache: swept", "files", res.Removed, "bytes", res.RemovedBytes)
	}
}
