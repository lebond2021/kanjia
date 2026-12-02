package httpapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// storageTarget is one directory the UI cares about: where recordings go, where
// the transcode cache goes, and where the database lives.
type storageTarget struct {
	Path      string `json:"path"`
	Exists    bool   `json:"exists"`
	Writable  bool   `json:"writable"`
	TotalByte uint64 `json:"total_bytes"`
	FreeByte  uint64 `json:"free_bytes"`
	UsedByte  uint64 `json:"used_bytes"`
	Message   string `json:"message,omitempty"`
}

// inspectStorage gathers everything the storage panel and the path checker need.
func inspectStorage(path string) storageTarget {
	out := storageTarget{Path: path}
	st, err := os.Stat(path)
	if err != nil || !st.IsDir() {
		out.Message = "目录不存在"
		if err == nil {
			out.Message = "不是一个目录"
		}
		return out
	}
	out.Exists = true
	if err := probeWritable(path); err != nil {
		out.Message = "目录不可写：" + err.Error()
		return out
	}
	out.Writable = true
	total, free, err := dirUsage(path)
	if err != nil {
		out.Message = "读取磁盘信息失败：" + err.Error()
		return out
	}
	out.TotalByte, out.FreeByte = total, free
	if total > free {
		out.UsedByte = total - free
	}
	return out
}

// probeWritable actually creates and removes a file. Permission bits lie on the
// fnOS fuse mounts (directories show d--------- while root can write), so the
// only trustworthy answer is a real write.
func probeWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".kanjia-probe-*")
	if err != nil {
		return err
	}
	name := f.Name()
	if _, err := f.Write([]byte("ok")); err != nil {
		f.Close()
		os.Remove(name)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(name)
		return err
	}
	return os.Remove(name)
}

// ensureDir makes sure a directory exists before probing it.
func ensureDir(path string) error {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return err
	}
	return nil
}

// storageSummary is the aggregate view: totals, growth and per-lens usage.
type storageSummary struct {
	Recordings storageTarget  `json:"recordings"`
	Cache      storageTarget  `json:"cache"`
	Data       storageTarget  `json:"data"`
	Count      int64          `json:"segments"`
	Bytes      int64          `json:"bytes"`
	OldestMS   int64          `json:"oldest_ms"`
	NewestMS   int64          `json:"newest_ms"`
	PerDay     int64          `json:"bytes_per_day"`
	DaysLeft   float64        `json:"days_left"`
	Lenses     []lensUsageRow `json:"lenses"`
}

type lensUsageRow struct {
	Lens     string `json:"lens"`
	Count    int64  `json:"count"`
	Bytes    int64  `json:"bytes"`
	OldestMS int64  `json:"oldest_ms"`
	NewestMS int64  `json:"newest_ms"`
}

// buildStorageSummary fills the numbers the dashboard and settings page show.
func (s *Server) buildStorageSummary(ctx context.Context) storageSummary {
	cfg := s.d.Cfg
	out := storageSummary{
		Recordings: inspectStorage(cfg.Storage.RecordingsDir),
		Cache:      inspectStorage(cfg.Storage.CacheDir),
		Data:       inspectStorage(cfg.DataDir),
	}
	agg, err := s.d.Store.SegmentUsage(ctx, "")
	if err == nil {
		out.Count = agg.Count
		out.Bytes = agg.Bytes
		out.OldestMS = agg.Oldest
		out.NewestMS = agg.Newest
	}
	if out.Bytes > 0 && out.NewestMS > out.OldestMS {
		span := out.NewestMS - out.OldestMS
		if span >= int64(time.Hour/time.Millisecond) {
			out.PerDay = int64(float64(out.Bytes) * float64(24*time.Hour/time.Millisecond) / float64(span))
		}
	}
	if out.PerDay > 0 && out.Recordings.FreeByte > 0 {
		out.DaysLeft = float64(out.Recordings.FreeByte) / float64(out.PerDay)
	}
	if lenses, err := s.d.Store.ListLenses(ctx, ""); err == nil {
		for _, l := range lenses {
			u, err := s.d.Store.SegmentUsage(ctx, l.ID)
			if err != nil {
				continue
			}
			out.Lenses = append(out.Lenses, lensUsageRow{
				Lens:     l.ID,
				Count:    u.Count,
				Bytes:    u.Bytes,
				OldestMS: u.Oldest,
				NewestMS: u.Newest,
			})
		}
	}
	return out
}

// cleanPath normalises user input and refuses relative paths or the root.
func cleanPath(p string) (string, bool) {
	p = filepath.Clean(p)
	if p == "." || p == "/" {
		return p, false
	}
	if !filepath.IsAbs(p) {
		return p, false
	}
	return p, true
}

// statDir reports whether path is an existing directory.
func statDir(p string) (string, error) {
	st, err := os.Stat(p)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", errors.New("不是目录")
	}
	return p, nil
}
