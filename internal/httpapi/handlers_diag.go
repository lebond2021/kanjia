package httpapi

import (
	"context"
	"encoding/json"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"kanjia/internal/version"
)

// collectInfo is the diagnostics view of /api/system/info: the same facts, but
// assembled as a plain map so it can be serialised into a bug report.
func (s *Server) collectInfo(ctx context.Context) map[string]any {
	cfg := s.d.Cfg
	out := map[string]any{
		"version":      version.Get(),
		"uptime_sec":   int64(time.Since(s.d.Started).Seconds()),
		"data_dir":     cfg.DataDir,
		"db_path":      cfg.DBPath(),
		"db_bytes":     fileSize(cfg.DBPath()),
		"cache_dir":    cfg.Storage.CacheDir,
		"recordings":   cfg.Storage.RecordingsDir,
		"motion_on":    cfg.Motion.Enabled,
		"ai_on":        cfg.AI.Enabled,
		"rtsp_addr":    cfg.RTSP.Addr,
		"db_footprint": dbFootprint(s),
	}
	if counts, err := s.d.Store.Counts(ctx); err == nil {
		out["counts"] = counts
	}
	if usage, err := s.d.Store.SegmentUsage(ctx, ""); err == nil {
		out["storage"] = usage
	}
	if s.d.Live != nil {
		out["encoder"] = s.d.Live.Encoder()
		out["live"] = s.d.Live.Stats()
		out["motion"] = s.d.Live.MotionStats()
		// The recorder block answers "is this lens writing right now, and in
		// which mode" without reading the filesystem.
		out["recorders"] = s.d.Live.RecorderStats()
	}
	return out
}

func dbFootprint(s *Server) map[string]int64 {
	db, wal := s.d.Store.Footprint()
	return map[string]int64{"db": db, "wal": wal}
}

// collectSettings projects the settings payload with every secret replaced, so
// a diagnostics bundle can be shared without leaking credentials.
func (s *Server) collectSettings(ctx context.Context) map[string]any {
	raw := s.settingsFrom(s.d.Cfg)
	b, err := json.Marshal(raw)
	if err != nil {
		return map[string]any{"error": "settings 序列化失败"}
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return map[string]any{"error": "settings 解析失败"}
	}
	for k := range m {
		if redactedKeys[k] {
			if v, _ := m[k].(string); v != "" {
				m[k] = "***"
			}
		}
	}
	return m
}

// collectProbes runs the cheap environment checks support would otherwise ask
// for over SSH: ffmpeg identity and encoders, ONNX runtime, VAAPI device,
// writable directories, RTSP listener.
func (s *Server) collectProbes(ctx context.Context) map[string]any {
	cfg := s.d.Cfg
	out := map[string]any{}
	out["ffmpeg_path"] = cfg.FFmpeg
	out["ffmpeg_version"] = firstLine(runBrief(ctx, cfg.FFmpeg, "-version"))

	enc := strings.ToLower(runBrief(ctx, cfg.FFmpeg, "-hide_banner", "-encoders"))
	out["has_libx264"] = strings.Contains(enc, "libx264")
	out["has_h264_vaapi"] = strings.Contains(enc, "h264_vaapi")

	lib := filepath.Join(cfg.Xiaomi.LibDir, "libmiot_camera_lite.so")
	out["miot_lib"] = fileExists(lib)
	out["ai_model"] = fileExists(cfg.AI.ModelPath)
	out["vaapi_device"] = fileExists("/dev/dri/renderD128")

	probe := map[string]any{}
	probe["recordings"] = probeWritable(cfg.Storage.RecordingsDir)
	probe["cache"] = probeWritable(cfg.Storage.CacheDir)
	probe["data"] = probeWritable(cfg.DataDir)
	out["writable"] = probe

	if cfg.RTSP.Enabled {
		conn, err := net.DialTimeout("tcp", cfg.RTSP.Addr, 700*time.Millisecond)
		if err != nil {
			out["rtsp_listening"] = false
			out["rtsp_error"] = err.Error()
		} else {
			_ = conn.Close()
			out["rtsp_listening"] = true
		}
	}
	return out
}

func runBrief(ctx context.Context, name string, args ...string) string {
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, name, args...)
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return ""
	}
	return string(out)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}
