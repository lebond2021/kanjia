package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"time"

	"kanjia/internal/hub"
	"kanjia/internal/recorder"
	"kanjia/internal/runtime"
	"kanjia/internal/version"
)

// handleHealth is the liveness probe used by the fnOS gateway and by scripts.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"uptime_s": int64(time.Since(s.d.Started).Seconds()),
	})
}

// handleVersion exposes build identity.
func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, version.Get())
}

type storageInfo struct {
	Path      string `json:"path"`
	TotalByte uint64 `json:"total_bytes"`
	FreeByte  uint64 `json:"free_bytes"`
}

type countsInfo struct {
	Cameras  int `json:"cameras"`
	Lenses   int `json:"lenses"`
	Segments int `json:"segments"`
	Events   int `json:"events"`
	Users    int `json:"users"`
}

type systemInfo struct {
	Version      version.Info         `json:"version"`
	UptimeSec    int64                `json:"uptime_sec"`
	DataDir      string               `json:"data_dir"`
	DBPath       string               `json:"db_path"`
	DBBytes      int64                `json:"db_bytes"`
	Recordings   storageInfo          `json:"recordings"`
	CacheDir     string               `json:"cache_dir"`
	Counts       countsInfo           `json:"counts"`
	XiaomiSource string               `json:"xiaomi_source"`
	XiaomiRegion string               `json:"xiaomi_region"`
	MiotLibReady bool                 `json:"miotlib_ready"`
	AIModelReady bool                 `json:"ai_model_ready"`
	AIEnabled    bool                 `json:"ai_enabled"`
	MotionOn     bool                 `json:"motion_enabled"`
	RTSPAddr     string               `json:"rtsp_addr"`
	Storage      storeSegment         `json:"storage"`
	Live         []hub.Stats          `json:"live,omitempty"`
	Motion       []runtime.MotionStat `json:"motion,omitempty"`
	Encoder      runtime.EncoderInfo  `json:"encoder"`
	// Recorders answers "is this lens writing right now, and in which mode"
	// without touching the filesystem.
	Recorders []recorder.RecorderStats `json:"recorders,omitempty"`
}

// storeSegment mirrors store.SegmentStats for the dashboard.
type storeSegment struct {
	Count  int64 `json:"count"`
	Bytes  int64 `json:"bytes"`
	Oldest int64 `json:"oldest_ms"`
	Newest int64 `json:"newest_ms"`
}

// handleSystemInfo is the authenticated dashboard summary.
func (s *Server) handleSystemInfo(w http.ResponseWriter, r *http.Request) {
	cfg := s.d.Cfg
	info := systemInfo{
		Version:      version.Get(),
		UptimeSec:    int64(time.Since(s.d.Started).Seconds()),
		DataDir:      cfg.DataDir,
		DBPath:       cfg.DBPath(),
		DBBytes:      fileSize(cfg.DBPath()),
		CacheDir:     cfg.Storage.CacheDir,
		XiaomiSource: cfg.Xiaomi.Source,
		XiaomiRegion: cfg.Xiaomi.Region,
		MiotLibReady: fileExists(filepath.Join(cfg.Xiaomi.LibDir, "libmiot_camera_lite.so")),
		AIModelReady: fileExists(cfg.AI.ModelPath),
		AIEnabled:    cfg.AI.Enabled,
		MotionOn:     cfg.Motion.Enabled,
		RTSPAddr:     cfg.RTSP.Addr,
	}
	info.Recordings = storageInfo{Path: cfg.Storage.RecordingsDir}
	if total, free, err := dirUsage(cfg.Storage.RecordingsDir); err == nil {
		info.Recordings.TotalByte = total
		info.Recordings.FreeByte = free
	}
	if st, err := s.d.Store.Counts(r.Context()); err != nil {
		s.d.Log.Warn("counts", "err", err)
	} else {
		info.Counts = countsInfo{
			Cameras:  st.Cameras,
			Lenses:   st.Lenses,
			Segments: st.Segments,
			Events:   st.Events,
			Users:    st.Users,
		}
	}
	if usage, err := s.d.Store.SegmentUsage(r.Context(), ""); err == nil {
		info.Storage = storeSegment{Count: usage.Count, Bytes: usage.Bytes, Oldest: usage.Oldest, Newest: usage.Newest}
	}
	info.Live = s.liveStats()
	if s.d.Live != nil {
		info.Motion = s.d.Live.MotionStats()
		info.Encoder = s.d.Live.Encoder()
		info.Recorders = s.d.Live.RecorderStats()
	}
	writeJSON(w, http.StatusOK, info)
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func fileSize(path string) int64 {
	st, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return st.Size()
}
