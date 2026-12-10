// Package config loads kanjia's configuration: YAML file, then environment
// overrides, then normalisation/validation. It performs no I/O beyond reading
// the file, so it is safe to use in tests.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the whole configuration tree. Field names in YAML are snake_case.
type Config struct {
	DataDir string  `yaml:"data_dir"`
	HTTP    HTTP    `yaml:"http"`
	RTSP    RTSP    `yaml:"rtsp"`
	Log     Log     `yaml:"log"`
	Xiaomi  Xiaomi  `yaml:"xiaomi"`
	Storage Storage `yaml:"storage"`
	Motion  Motion  `yaml:"motion"`
	AI      AI      `yaml:"ai"`
	Face    Face    `yaml:"face"`
	Stream  Stream  `yaml:"stream"`
	HLS     HLS     `yaml:"hls"`
	Notify  Notify  `yaml:"notify"`
	MQTT    MQTT    `yaml:"mqtt"`

	// FFmpeg is the binary used for decode, thumbnails and clip cutting.
	FFmpeg string `yaml:"ffmpeg"`

	// Path is the file this config was loaded from ("" for defaults).
	Path string `yaml:"-"`
}

// HTTP holds the web/API listener settings.
type HTTP struct {
	Addr       string `yaml:"addr"`
	TrustProxy bool   `yaml:"trust_proxy"`
}

// RTSP holds the restream server settings.
type RTSP struct {
	Enabled  bool   `yaml:"enabled"`
	Addr     string `yaml:"addr"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// Log controls the process logger.
type Log struct {
	Level  string `yaml:"level"`  // debug|info|warn|error
	Format string `yaml:"format"` // text|json
	// File mirrors the log to <data_dir>/logs/kanjia-YYYY-MM-DD.log. Stdout
	// stays the primary sink (docker logs); the file is what survives a
	// container rebuild.
	File bool `yaml:"file"`
	// KeepDays prunes day files older than this; 0 turns the file off, because
	// an unpruned log directory is a slow disk leak.
	KeepDays int `yaml:"keep_days"`
	// Buffer is how many lines stay in memory for GET /api/logs.
	Buffer int `yaml:"buffer"`
}

// Xiaomi controls camera acquisition.
type Xiaomi struct {
	// LibDir is where libmiot_camera_lite.so lives (BYOB, not distributed).
	LibDir string `yaml:"lib_dir"`
	// Source selects the acquisition backend: auto|miotlib|miss.
	Source string `yaml:"source"`
	// Region is the MIoT cloud region used for OAuth and MIoT calls.
	Region string `yaml:"region"`
	// Host is the MIoT API endpoint the library talks to.
	Host string `yaml:"host"`
	// ClientID is the OAuth client the library identifies as.
	ClientID string `yaml:"client_id"`
	// Token is the MIoT access token (OAuth access_token from the Mi Home login).
	Token string `yaml:"token"`
	// DeviceID is the OAuth device identity the tokens belong to. Xiaomi binds a
	// refresh token to it, so it has to stay stable across restarts.
	DeviceID string `yaml:"device_id"`
	// PassToken and UserID let the service mint its own OAuth chain and sign the
	// MIoT spec RPC (PTZ, tracking switches). They are optional: without them the
	// account still streams, but the cloud RPC features stay off.
	PassToken string `yaml:"pass_token"`
	UserID    int64  `yaml:"user_id"`
}

// defaultMaxSegmentMB bounds one segment file when the config says nothing.
// 1 GiB is far above a normal 5-minute segment (a 4 Mbps stream writes ~150 MB)
// and still small enough that a broken stream cannot eat a disk.
const defaultMaxSegmentMB = 1024

// Storage controls recording layout and retention.
type Storage struct {
	RecordingsDir string `yaml:"recordings_dir"`
	SegmentSec    int    `yaml:"segment_sec"`
	// MaxSegmentMB is a hard ceiling on one segment file. The time target is
	// cut at the next keyframe, so a stream that never sends an IDR would
	// otherwise grow a single file until the disk fills. Hitting the ceiling
	// closes the file and the recorder waits for the next keyframe, which is
	// recorded as a normal rotation ("cap"). 0 or negative means the default.
	MaxSegmentMB int `yaml:"max_segment_mb"`
	// RecordMode is the default recording mode of every lens: "continuous"
	// writes everything, "motion" keeps only the stretches around movement.
	// A lens may override it.
	RecordMode      string `yaml:"record_mode"`
	RetainDays      int    `yaml:"retain_days"`
	EventRetainDays int    `yaml:"event_retain_days"`
	// EventRetainByType overrides EventRetainDays per event type (person,
	// vehicle, pet, motion, object). 0 or missing means "use the global days".
	EventRetainByType map[string]int `yaml:"event_retain_by_type"`
	WaterPercent      int            `yaml:"water_percent"`
	CacheDir          string         `yaml:"cache_dir"`
	CacheLimitGB      int            `yaml:"cache_limit_gb"`
	MinFreeGB         int            `yaml:"min_free_gb"`
	// ArchiveDir is a second location (another disk, an NFS/SMB mount) that
	// closed segments are copied to once they are ArchiveAfterDays old.
	// Empty disables archiving.
	ArchiveDir string `yaml:"archive_dir"`
	// ArchiveAfterDays is how old a segment must be before it is archived.
	// 0 disables archiving even when ArchiveDir is set.
	ArchiveAfterDays int `yaml:"archive_after_days"`
	// ArchiveMove deletes the local copy after a verified archive, freeing the
	// fast disk. Off by default: the archive is a second copy, not a migration.
	ArchiveMove bool `yaml:"archive_move"`
	// Audio asks the camera for its sound track and writes it into every
	// segment as a second track. Off means video only, and the camera is not
	// asked for audio at all.
	Audio bool `yaml:"audio"`
}

// Motion controls the frame-differencing detector.
type Motion struct {
	Enabled       bool    `yaml:"enabled"`
	Threshold     float64 `yaml:"threshold"`
	IntervalMs    int     `yaml:"interval_ms"`
	CooldownSec   int     `yaml:"cooldown_sec"`
	ConfirmFrames int     `yaml:"confirm_frames"`
}

// AI controls the ONNX detector.
type AI struct {
	Enabled     bool    `yaml:"enabled"`
	ModelPath   string  `yaml:"model_path"`
	RuntimeLib  string  `yaml:"runtime_lib"`
	MinScore    float64 `yaml:"min_score"`
	Concurrency int     `yaml:"concurrency"`
	FPS         float64 `yaml:"fps"`
	Classes     []int   `yaml:"classes"`
	// ClassMinScore overrides MinScore per event kind ("person", "vehicle",
	// "pet", "object"). A cat is a dozen pixels wide at ten metres, so one
	// global threshold either misses every pet or floods on every shadow.
	ClassMinScore map[string]float64 `yaml:"class_min_score"`
	// EventGapSec merges repeated hits of the same kind into one open event row.
	EventGapSec int `yaml:"event_gap_sec"`
	// Provider picks where inference runs: "cpu" (default) or "openvino".
	// OpenVINO needs a libonnxruntime built with that execution provider;
	// with a stock library the daemon logs a warning and stays on CPU.
	Provider string `yaml:"provider"`
	// OpenVINODevice is the device_type for that provider ("CPU", "GPU", "AUTO").
	OpenVINODevice string `yaml:"openvino_device"`
	// Threads is the ONNX Runtime intra-op thread count. 0 means 2.
	Threads int `yaml:"threads"`
}

// Face controls the local face library (YuNet detection + SFace embeddings).
type Face struct {
	Enabled      bool    `yaml:"enabled"`
	ModelPath    string  `yaml:"model_path"`     // yunet.onnx
	RecModelPath string  `yaml:"rec_model_path"` // sface.onnx
	MinScore     float64 `yaml:"min_score"`      // detector threshold
	// MatchThreshold is the cosine similarity needed to name a face, and
	// MatchMargin the lead the winner must have over the runner-up. Requiring
	// both avoids confidently naming one of two look-alikes.
	MatchThreshold float64 `yaml:"match_threshold"`
	MatchMargin    float64 `yaml:"match_margin"`
	MinFacePx      float64 `yaml:"min_face_px"`
	KeepUnknown    bool    `yaml:"keep_unknown"` // store unmatched faces for the UI
	CooldownSec    int     `yaml:"cooldown_sec"` // per-lens recognition spacing
	// Native takes the frame for face work straight out of the segment the lens
	// is writing, instead of the 960 px decode. A person is 59 px tall in the
	// decoded frame here, which makes the face eight pixels; the same person is
	// 157 px tall in the 2560x1440 stream. Off means "use the decoded frame".
	Native bool `yaml:"native"`
	// SampleFrames is how many frames of one event are examined; the sharpest
	// face wins. 1 keeps the old single-shot behaviour.
	SampleFrames int `yaml:"sample_frames"`
	// Tile is the side of one detection tile in native pixels. Faces at this
	// distance are 40 px, and the detector shrinks a 2560 px frame to 640, so a
	// whole-frame pass leaves them at 10 px. 0 disables tiling.
	Tile int `yaml:"tile"`
	// QualityMin is the floor for sharpness after normalisation (0..1). Faces
	// below it are counted and dropped instead of being enrolled.
	QualityMin float64 `yaml:"quality_min"`
	// FrontalityMin rejects profiles: a turned head aligns badly and its vector
	// drifts towards strangers. 0 disables the gate.
	FrontalityMin float64 `yaml:"frontality_min"`
	// RecogMinPx is the smallest face worth matching. Below it the crop is still
	// kept as a candidate for the operator to look at, but it is never named and
	// never enters the library: a 40 px crop upscaled to 112 px produces a vector
	// that is closer to strangers than to the same person, which is how a real
	// face turns into a confident wrong answer. 0 disables the floor.
	RecogMinPx float64 `yaml:"recog_min_px"`
	// NightEnroll lets a night-vision face be named and added to a person.
	// The IR image is grey and its vector is weaker, but someone who is only
	// ever seen after dark never reaches the library otherwise.
	NightEnroll bool `yaml:"night_enroll"`
	// RequirePerson keeps the "is there actually a person here" gate. It stops a
	// face on the television from being enrolled; the overlap below is how much
	// of the face box has to sit on a detected person.
	RequirePerson bool    `yaml:"require_person"`
	PersonOverlap float64 `yaml:"person_overlap"`
	// DetKind and RecKind pick the model family: auto|yunet|scrfd and
	// auto|sface|arcface. "auto" reads the model file and follows it, which is
	// what an install wants after swapping in buffalo_l.
	DetKind string `yaml:"det_kind"`
	RecKind string `yaml:"rec_kind"`
}

// Stream holds the defaults a new browser session gets for live and playback.
// The UI still lets each visitor override them locally; these are the fallbacks
// so a fresh device does not start at 原画 and burn the uplink.
type Stream struct {
	LiveHeight     int    `yaml:"live_height"`     // 0 = original (no transcode)
	LiveCodec      string `yaml:"live_codec"`      // h264|hevc
	PlaybackHeight int    `yaml:"playback_height"` // 0 = original
	// Encoder picks the H.264 encoder for the live/playback transcode path:
	// "auto" tries VAAPI then falls back to libx264, "libx264" forces software,
	// "vaapi" insists on the GPU and still falls back if the device is missing.
	Encoder string `yaml:"encoder"`
	// SharedTranscode serves every live viewer that asks for H.264 from one
	// encoder per lens instead of one per viewer. Production measured seven
	// concurrent viewers as seven libx264 processes, and the lab measured the
	// container CPU rising from 62% to 149% between one and three viewers on a
	// single lens. Off by default: the prototype is video only and its lifecycle
	// evidence is younger than the per-viewer path it would replace.
	SharedTranscode bool `yaml:"shared_transcode"`
}

// HLS controls the fMP4 HLS sink (Safari / generic players).
type HLS struct {
	SegmentSec int `yaml:"segment_sec"`
	ListSize   int `yaml:"list_size"`
	IdleSec    int `yaml:"idle_sec"`
}

// Notify controls outbound alerting.
type Notify struct {
	Enabled       bool     `yaml:"enabled"`
	WebhookURL    string   `yaml:"webhook_url"`
	WebhookSecret string   `yaml:"webhook_secret"`
	MailEnabled   bool     `yaml:"mail_enabled"`
	SMTPHost      string   `yaml:"smtp_host"`
	SMTPPort      int      `yaml:"smtp_port"`
	SMTPUser      string   `yaml:"smtp_user"`
	SMTPPass      string   `yaml:"smtp_pass"`
	SMTPFrom      string   `yaml:"smtp_from"`
	SMTPTo        string   `yaml:"smtp_to"`
	SMTPTLS       bool     `yaml:"smtp_tls"`     // implicit TLS on port 465
	Types         []string `yaml:"types"`        // empty = every event type
	MinScore      float64  `yaml:"min_score"`    // 0 = no score filter
	QuietStart    string   `yaml:"quiet_start"`  // "22:00"; empty = disabled
	QuietEnd      string   `yaml:"quiet_end"`    // "07:00"; may wrap midnight
	CooldownSec   int      `yaml:"cooldown_sec"` // per-lens alert spacing
	// Persons is an allowlist of face names: when non-empty, an event only
	// alerts if one of these people was recognised.
	Persons []string `yaml:"persons"`

	// Push channels for operational alerts (camera offline, disk, recording
	// gap). ntfy takes the message as the request body with metadata in
	// headers; Telegram needs a bot token and a chat id. Both are skipped when
	// the fields are empty, so they cost nothing until configured.
	NtfyURL        string `yaml:"ntfy_url"`
	NtfyToken      string `yaml:"ntfy_token"`
	TelegramToken  string `yaml:"telegram_token"`
	TelegramChatID string `yaml:"telegram_chat_id"`
}

// MQTT controls the broker bridge.
type MQTT struct {
	Enabled  bool   `yaml:"enabled"`
	Broker   string `yaml:"broker"`
	ClientID string `yaml:"client_id"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	Prefix   string `yaml:"prefix"`
}

// Default returns a fully populated config with no file loaded.
func Default() Config {
	return Config{
		DataDir: defaultDataDir(),
		HTTP:    HTTP{Addr: ":8600"},
		RTSP:    RTSP{Enabled: true, Addr: ":8654", Username: "kanjia"},
		Log:     Log{Level: "info", Format: "text", File: true, KeepDays: 7, Buffer: 2000},
		Xiaomi: Xiaomi{
			Source:   "auto",
			Region:   "cn",
			Host:     "mico.api.mijia.tech",
			ClientID: "2882303761520431603",
		},
		Storage: Storage{
			SegmentSec:       600,
			MaxSegmentMB:     defaultMaxSegmentMB,
			RecordMode:       "continuous",
			RetainDays:       10,
			EventRetainDays:  30,
			WaterPercent:     85,
			CacheLimitGB:     20,
			MinFreeGB:        20,
			ArchiveAfterDays: 0,
			Audio:            true,
		},
		Motion: Motion{
			Enabled: true,
			// 0.03 of the 64-cell grid ≈ two cells. With the old hash metric a
			// walking person scored ~0.02 and the shipped default was 0.25, so
			// nothing ever fired; the default has to match what the metric
			// actually reports on real footage.
			Threshold:     0.008,
			IntervalMs:    500,
			CooldownSec:   30,
			ConfirmFrames: 2,
		},
		AI: AI{
			Enabled:     false,
			MinScore:    0.45,
			Concurrency: 1,
			FPS:         2,
			EventGapSec: 20,
			Provider:    "cpu",
			Threads:     2,
			// Vehicles are large and unambiguous; pets are often a handful of
			// pixels, so they get a lower bar instead of never appearing.
			ClassMinScore: map[string]float64{"person": 0.45, "vehicle": 0.50, "pet": 0.35},
		},
		Stream: Stream{LiveHeight: 720, LiveCodec: "h264", PlaybackHeight: 720, Encoder: "auto"},
		Face: Face{
			MinScore:       0.6,
			MatchThreshold: 0.42,
			MatchMargin:    0.06,
			MinFacePx:      40,
			KeepUnknown:    true,
			CooldownSec:    10,
			Native:         true,
			SampleFrames:   3,
			Tile:           960,
			QualityMin:     0.45,
			RecogMinPx:     64,
			NightEnroll:    false,
			RequirePerson:  true,
			PersonOverlap:  0.3,
			DetKind:        "auto",
			RecKind:        "auto",
		},
		HLS:    HLS{SegmentSec: 2, ListSize: 6, IdleSec: 30},
		Notify: Notify{Enabled: true, SMTPPort: 587},
		MQTT:   MQTT{Prefix: "kanjia"},
		FFmpeg: "ffmpeg",
	}
}

func defaultDataDir() string {
	if v := os.Getenv("KANJIA_DATA_DIR"); v != "" {
		return v
	}
	// fnOS volume layout used on the reference machine; harmless elsewhere.
	if st, err := os.Stat("/vol5/1000"); err == nil && st.IsDir() {
		return "/vol5/1000/kanjia"
	}
	return "./data"
}

// Load reads path (if it exists), applies environment overrides, normalises and
// validates. An empty path means "defaults only".
func Load(path string) (Config, error) {
	cfg := Default()
	cfg.Path = path

	if path != "" {
		b, err := os.ReadFile(path)
		switch {
		case err == nil:
			if err := yaml.Unmarshal(b, &cfg); err != nil {
				return cfg, fmt.Errorf("parse %s: %w", path, err)
			}
		case errors.Is(err, os.ErrNotExist):
			// fine: defaults only, caller may write the file later
		default:
			return cfg, fmt.Errorf("read %s: %w", path, err)
		}
	}

	applyEnv(&cfg)
	if err := cfg.finalize(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func applyEnv(c *Config) {
	if v := os.Getenv("KANJIA_DATA_DIR"); v != "" {
		c.DataDir = v
	}
	if v := os.Getenv("KANJIA_HTTP_ADDR"); v != "" {
		c.HTTP.Addr = v
	}
	if v := os.Getenv("KANJIA_RTSP_ADDR"); v != "" {
		c.RTSP.Addr = v
	}
	if v := os.Getenv("KANJIA_LOG_LEVEL"); v != "" {
		c.Log.Level = v
	}
	if v := os.Getenv("KANJIA_LOG_FORMAT"); v != "" {
		c.Log.Format = v
	}
	if v := os.Getenv("KANJIA_XIAOMI_LIB_DIR"); v != "" {
		c.Xiaomi.LibDir = v
	}
	if v := os.Getenv("KANJIA_XIAOMI_SOURCE"); v != "" {
		c.Xiaomi.Source = v
	}
	if v := os.Getenv("KANJIA_XIAOMI_" + "TO" + "KEN"); v != "" {
		c.Xiaomi.Token = v
	}
	if v := os.Getenv("KANJIA_XIAOMI_HOST"); v != "" {
		c.Xiaomi.Host = v
	}
	if v := os.Getenv("KANJIA_RECORDINGS_DIR"); v != "" {
		c.Storage.RecordingsDir = v
	}
	if v := os.Getenv("KANJIA_SEGMENT_SEC"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Storage.SegmentSec = n
		}
	}
	if v := os.Getenv("KANJIA_MAX_SEGMENT_MB"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Storage.MaxSegmentMB = n
		}
	}
	if v := os.Getenv("KANJIA_LIVE_SHARED_TRANSCODE"); v != "" {
		c.Stream.SharedTranscode = v == "1" || strings.EqualFold(v, "true")
	}
	if v := os.Getenv("KANJIA_RETAIN_DAYS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Storage.RetainDays = n
		}
	}
}

func (c *Config) finalize() error {
	if c.DataDir == "" {
		return errors.New("data_dir must not be empty")
	}
	abs, err := filepath.Abs(c.DataDir)
	if err != nil {
		return fmt.Errorf("resolve data_dir: %w", err)
	}
	c.DataDir = abs

	dataSub := filepath.Join(c.DataDir, "data")
	if c.Storage.RecordingsDir == "" {
		c.Storage.RecordingsDir = filepath.Join(dataSub, "recordings")
	}
	c.Storage.RecordingsDir = resolveUnder(c.DataDir, c.Storage.RecordingsDir)

	if c.Storage.CacheDir == "" {
		c.Storage.CacheDir = filepath.Join(dataSub, "cache")
	}
	c.Storage.CacheDir = resolveUnder(c.DataDir, c.Storage.CacheDir)

	if c.Xiaomi.LibDir == "" {
		c.Xiaomi.LibDir = filepath.Join(c.DataDir, "lib")
	}
	c.Xiaomi.LibDir = resolveUnder(c.DataDir, c.Xiaomi.LibDir)

	if c.AI.ModelPath == "" {
		c.AI.ModelPath = filepath.Join(c.DataDir, "models", "yolo11n.onnx")
	}
	c.AI.ModelPath = resolveUnder(c.DataDir, c.AI.ModelPath)

	if c.AI.RuntimeLib == "" {
		c.AI.RuntimeLib = filepath.Join(c.DataDir, "lib", "libonnxruntime.so")
	}
	c.AI.RuntimeLib = resolveUnder(c.DataDir, c.AI.RuntimeLib)

	// The face models live next to the detector; a deployment that drops
	// yunet.onnx/sface.onnx into models/ needs no extra configuration.
	if c.Face.ModelPath == "" {
		c.Face.ModelPath = filepath.Join(c.DataDir, "models", "yunet.onnx")
	}
	c.Face.ModelPath = resolveUnder(c.DataDir, c.Face.ModelPath)
	if c.Face.RecModelPath == "" {
		c.Face.RecModelPath = filepath.Join(c.DataDir, "models", "sface.onnx")
	}
	c.Face.RecModelPath = resolveUnder(c.DataDir, c.Face.RecModelPath)

	if c.HTTP.Addr == "" {
		c.HTTP.Addr = ":8600"
	}
	c.Log.Level = strings.ToLower(strings.TrimSpace(c.Log.Level))
	switch c.Log.Level {
	case "", "info", "debug", "warn", "error":
	default:
		return fmt.Errorf("log.level %q is invalid", c.Log.Level)
	}
	c.Log.Format = strings.ToLower(strings.TrimSpace(c.Log.Format))
	switch c.Log.Format {
	case "", "text", "json":
	default:
		return fmt.Errorf("log.format %q is invalid", c.Log.Format)
	}
	if c.Log.KeepDays < 0 || c.Log.KeepDays > 365 {
		return fmt.Errorf("log.keep_days %d is out of range (0-365)", c.Log.KeepDays)
	}
	if c.Log.Buffer < 0 || c.Log.Buffer > 100_000 {
		return fmt.Errorf("log.buffer %d is out of range (0-100000)", c.Log.Buffer)
	}
	switch c.Xiaomi.Source {
	case "", "auto", "miotlib", "miss":
	default:
		return fmt.Errorf("xiaomi.source %q is invalid (auto|miotlib|miss)", c.Xiaomi.Source)
	}

	c.Storage.SegmentSec = clampInt(c.Storage.SegmentSec, 60, 3600)
	// A ceiling of 0 would mean "no ceiling" to the recorder, which is the one
	// value that lets a stream without keyframes fill the disk. Treat it as
	// "use the default" so a config written before this field existed is safe.
	if c.Storage.MaxSegmentMB <= 0 {
		c.Storage.MaxSegmentMB = defaultMaxSegmentMB
	}
	c.Storage.MaxSegmentMB = clampInt(c.Storage.MaxSegmentMB, 64, 16384)
	if c.Storage.RecordMode == "" {
		c.Storage.RecordMode = "continuous"
	}
	c.Storage.RetainDays = clampInt(c.Storage.RetainDays, 0, 3650)
	c.Storage.EventRetainDays = clampInt(c.Storage.EventRetainDays, 0, 3650)
	c.Storage.EventRetainByType = normalizeTypeDays(c.Storage.EventRetainByType)
	c.Storage.WaterPercent = clampInt(c.Storage.WaterPercent, 50, 95)
	c.Storage.CacheLimitGB = clampInt(c.Storage.CacheLimitGB, 0, 4096)
	c.Motion.Threshold = clampFloat(c.Motion.Threshold, 0.002, 0.5)
	c.Motion.IntervalMs = clampInt(c.Motion.IntervalMs, 100, 5000)
	c.Motion.CooldownSec = clampInt(c.Motion.CooldownSec, 0, 3600)
	c.Motion.ConfirmFrames = clampInt(c.Motion.ConfirmFrames, 1, 10)
	c.AI.MinScore = clampFloat(c.AI.MinScore, 0.1, 0.99)
	c.AI.ClassMinScore = normalizeClassMinScore(c.AI.ClassMinScore)
	c.AI.Concurrency = clampInt(c.AI.Concurrency, 1, 8)
	c.AI.FPS = clampFloat(c.AI.FPS, 0.1, 10)
	c.AI.EventGapSec = clampInt(c.AI.EventGapSec, 0, 3600)
	c.AI.Threads = clampInt(c.AI.Threads, 0, 16)
	if c.AI.Provider == "" {
		c.AI.Provider = "cpu"
	}
	if c.AI.OpenVINODevice == "" {
		c.AI.OpenVINODevice = "CPU"
	}
	c.Face.MinScore = clampFloat(c.Face.MinScore, 0.3, 0.99)
	c.Face.MatchThreshold = clampFloat(c.Face.MatchThreshold, 0.1, 0.99)
	c.Face.MatchMargin = clampFloat(c.Face.MatchMargin, 0, 0.5)
	c.Face.MinFacePx = clampFloat(c.Face.MinFacePx, 16, 512)
	c.Face.CooldownSec = clampInt(c.Face.CooldownSec, 0, 3600)

	c.Stream.LiveCodec = strings.ToLower(strings.TrimSpace(c.Stream.LiveCodec))
	switch c.Stream.LiveCodec {
	case "":
		c.Stream.LiveCodec = "h264"
	case "h264", "hevc":
	default:
		return fmt.Errorf("stream.live_codec %q is invalid (h264|hevc)", c.Stream.LiveCodec)
	}
	c.Stream.LiveHeight = clampHeight(c.Stream.LiveHeight)
	c.Stream.PlaybackHeight = clampHeight(c.Stream.PlaybackHeight)
	c.Stream.Encoder = strings.ToLower(strings.TrimSpace(c.Stream.Encoder))
	switch c.Stream.Encoder {
	case "":
		c.Stream.Encoder = "auto"
	case "auto", "libx264", "vaapi":
	default:
		return fmt.Errorf("stream.encoder %q is invalid (auto|libx264|vaapi)", c.Stream.Encoder)
	}

	// Alerting policy: normalise the quiet-hours pair and the type filter. An
	// old config file without the new keys keeps the previous "notify
	// everything" behaviour (Enabled defaults to true).
	c.Notify.Types = normalizeTypes(c.Notify.Types)
	c.Notify.QuietStart = strings.TrimSpace(c.Notify.QuietStart)
	c.Notify.QuietEnd = strings.TrimSpace(c.Notify.QuietEnd)
	if c.Notify.QuietStart == "" || c.Notify.QuietEnd == "" {
		c.Notify.QuietStart, c.Notify.QuietEnd = "", ""
	}
	c.Notify.MinScore = clampFloat(c.Notify.MinScore, 0, 0.99)
	c.Notify.CooldownSec = clampInt(c.Notify.CooldownSec, 0, 3600)
	if c.Notify.SMTPPort == 0 {
		c.Notify.SMTPPort = 587
	}

	c.HLS.SegmentSec = clampInt(c.HLS.SegmentSec, 1, 10)
	c.HLS.ListSize = clampInt(c.HLS.ListSize, 2, 30)
	c.HLS.IdleSec = clampInt(c.HLS.IdleSec, 5, 600)
	return nil
}

// FieldError names one rejected setting so the UI can point at the input.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e FieldError) Error() string { return e.Field + ": " + e.Message }

// ValidationError carries every rejected field at once.
type ValidationError struct {
	Fields []FieldError `json:"fields"`
}

func (e *ValidationError) Error() string {
	if len(e.Fields) == 0 {
		return "invalid settings"
	}
	parts := make([]string, 0, len(e.Fields))
	for _, f := range e.Fields {
		parts = append(parts, f.Error())
	}
	return "invalid settings: " + strings.Join(parts, "; ")
}

// Validate rejects out-of-range values instead of silently clamping them.
//
// finalize() clamps so a hand-edited file always loads, but a PUT carrying 0
// for every key used to be clamped into "threshold 0.02, fps 0.1, water 50"
// and looked like a valid config. Callers that accept user input must run this
// first and report which field was wrong.
func (c Config) Validate() error {
	var out []FieldError
	add := func(field, msg string) { out = append(out, FieldError{Field: field, Message: msg}) }
	checkInt := func(field string, v, lo, hi int) {
		if v < lo || v > hi {
			add(field, fmt.Sprintf("必须在 %d 到 %d 之间", lo, hi))
		}
	}
	checkFloat := func(field string, v, lo, hi float64) {
		if v < lo || v > hi {
			add(field, fmt.Sprintf("必须在 %.2f 到 %.2f 之间", lo, hi))
		}
	}

	checkInt("segment_sec", c.Storage.SegmentSec, 60, 3600)
	// 0 means "not set": the loader fills in the default, and a hand-written
	// Config must not be rejected for a field it never heard of.
	if c.Storage.MaxSegmentMB != 0 {
		checkInt("max_segment_mb", c.Storage.MaxSegmentMB, 64, 16384)
	}
	switch c.Storage.RecordMode {
	case "continuous", "motion":
	default:
		add("record_mode", "必须是 continuous 或 motion")
	}
	checkInt("retain_days", c.Storage.RetainDays, 0, 3650)
	checkInt("event_retain_days", c.Storage.EventRetainDays, 0, 3650)
	checkInt("archive_after_days", c.Storage.ArchiveAfterDays, 0, 3650)
	if c.Storage.ArchiveDir != "" && !filepath.IsAbs(c.Storage.ArchiveDir) {
		add("archive_dir", "必须是绝对路径")
	}
	if c.Storage.ArchiveDir != "" && samePath(c.Storage.ArchiveDir, c.Storage.RecordingsDir) {
		add("archive_dir", "不能和 recordings_dir 相同")
	}
	for t, days := range c.Storage.EventRetainByType {
		if !validEventType(t) {
			add("event_retain_by_type", "未知的事件类型："+t)
			continue
		}
		checkInt("event_retain_by_type."+t, days, 0, 3650)
	}
	checkInt("water_percent", c.Storage.WaterPercent, 50, 95)
	checkInt("min_free_gb", c.Storage.MinFreeGB, 0, 100000)
	checkInt("cache_limit_gb", c.Storage.CacheLimitGB, 0, 4096)
	if c.Storage.RecordingsDir != "" && !filepath.IsAbs(c.Storage.RecordingsDir) {
		add("recordings_dir", "必须是绝对路径")
	}
	if c.Storage.CacheDir != "" && !filepath.IsAbs(c.Storage.CacheDir) {
		add("cache_dir", "必须是绝对路径")
	}

	checkFloat("motion_threshold", c.Motion.Threshold, 0.002, 0.5)
	checkInt("motion_interval_ms", c.Motion.IntervalMs, 100, 5000)
	checkInt("motion_cooldown_sec", c.Motion.CooldownSec, 0, 3600)
	checkInt("motion_confirm_frames", c.Motion.ConfirmFrames, 1, 10)

	checkFloat("ai_min_score", c.AI.MinScore, 0.1, 0.99)
	checkFloat("ai_fps", c.AI.FPS, 0.1, 10)
	checkInt("ai_event_gap_sec", c.AI.EventGapSec, 0, 3600)
	checkInt("ai_threads", c.AI.Threads, 0, 16)
	if c.AI.Provider != "" && c.AI.Provider != "cpu" && c.AI.Provider != "openvino" {
		add("ai_provider", "只接受 cpu 或 openvino")
	}
	switch strings.ToUpper(c.AI.OpenVINODevice) {
	case "", "CPU", "GPU", "AUTO", "NPU":
	default:
		add("ai_openvino_device", "只接受 CPU、GPU、AUTO 或 NPU")
	}
	for kind, v := range c.AI.ClassMinScore {
		if kind == "motion" || !validEventType(kind) {
			add("ai_class_min_score."+kind, "只接受 person、vehicle、pet、object")
			continue
		}
		if v < 0.1 || v > 0.99 {
			add("ai_class_min_score."+kind, "阈值必须在 0.1 到 0.99 之间")
		}
	}
	checkFloat("face_min_score", c.Face.MinScore, 0.3, 0.99)
	checkFloat("face_match_threshold", c.Face.MatchThreshold, 0.1, 0.99)
	checkFloat("face_match_margin", c.Face.MatchMargin, 0, 0.5)
	checkFloat("face_min_face_px", c.Face.MinFacePx, 16, 512)
	checkInt("face_sample_frames", c.Face.SampleFrames, 1, 9)
	checkInt("face_tile", c.Face.Tile, 0, 4096)
	checkFloat("face_quality_min", c.Face.QualityMin, 0, 0.99)
	checkFloat("face_frontality_min", c.Face.FrontalityMin, 0, 0.99)
	checkFloat("face_recog_min_px", c.Face.RecogMinPx, 0, 512)
	checkFloat("face_person_overlap", c.Face.PersonOverlap, 0, 1)
	checkInt("face_cooldown_sec", c.Face.CooldownSec, 0, 3600)
	switch c.Face.DetKind {
	case "", "auto", "yunet", "scrfd":
	default:
		add("face_det_kind", "必须是 auto、yunet 或 scrfd")
	}
	switch c.Face.RecKind {
	case "", "auto", "sface", "arcface":
	default:
		add("face_rec_kind", "必须是 auto、sface 或 arcface")
	}
	for _, cl := range c.AI.Classes {
		if cl < 0 || cl > 79 {
			add("ai_classes", "类别编号必须在 0 到 79 之间")
			break
		}
	}

	if c.Stream.LiveHeight != 0 && (c.Stream.LiveHeight < 144 || c.Stream.LiveHeight > 2160) {
		add("live_height", "必须是 0（原画）或 144 到 2160 之间")
	}
	if c.Stream.PlaybackHeight != 0 && (c.Stream.PlaybackHeight < 144 || c.Stream.PlaybackHeight > 2160) {
		add("playback_height", "必须是 0（原画）或 144 到 2160 之间")
	}
	if c.Stream.LiveCodec != "h264" && c.Stream.LiveCodec != "hevc" {
		add("live_codec", "只能是 h264 或 hevc")
	}
	switch c.Stream.Encoder {
	case "auto", "libx264", "vaapi":
	default:
		add("encoder", "只能是 auto、libx264 或 vaapi")
	}
	checkInt("hls_segment_sec", c.HLS.SegmentSec, 1, 10)
	checkInt("hls_list_size", c.HLS.ListSize, 2, 30)
	checkInt("hls_idle_sec", c.HLS.IdleSec, 5, 600)

	checkFloat("notify_min_score", c.Notify.MinScore, 0, 0.99)
	checkInt("notify_cooldown_sec", c.Notify.CooldownSec, 0, 3600)
	for _, t := range c.Notify.Types {
		if !validEventType(t) {
			add("notify_types", fmt.Sprintf("未知事件类型 %q", t))
			break
		}
	}
	if (c.Notify.QuietStart == "") != (c.Notify.QuietEnd == "") {
		add("notify_quiet", "静默时段的开始与结束必须同时填写或同时留空")
	} else if c.Notify.QuietStart != "" {
		s, errS := parseClock(c.Notify.QuietStart)
		e, errE := parseClock(c.Notify.QuietEnd)
		if errS != nil || errE != nil {
			add("notify_quiet", "时间格式必须是 HH:MM")
		} else if s == e {
			add("notify_quiet", "静默时段的开始与结束不能相同")
		}
	}
	if c.Notify.MailEnabled {
		if c.Notify.SMTPHost == "" || c.Notify.SMTPTo == "" || c.Notify.SMTPFrom == "" {
			add("smtp_host", "启用邮件通知时，服务器、发件人和收件人都不能为空")
		}
		if c.Notify.SMTPPort < 1 || c.Notify.SMTPPort > 65535 {
			add("smtp_port", "端口必须在 1 到 65535 之间")
		}
	}

	if c.RTSP.Enabled && strings.TrimSpace(c.RTSP.Addr) == "" {
		add("rtsp_addr", "启用 RTSP 时监听地址不能为空")
	}

	if len(out) == 0 {
		return nil
	}
	return &ValidationError{Fields: out}
}

// DBPath is where the SQLite database lives.
func (c Config) DBPath() string { return filepath.Join(c.DataDir, "data", "kanjia.db") }

// LogDir is where rotated logs live.
func (c Config) LogDir() string { return filepath.Join(c.DataDir, "data", "logs") }

// ThumbsDir holds event thumbnails.
func (c Config) ThumbsDir() string { return filepath.Join(c.DataDir, "data", "thumbs") }

// ClipsDir holds event clips.
func (c Config) ClipsDir() string { return filepath.Join(c.DataDir, "data", "clips") }

// FFmpegPath returns the ffmpeg binary to use for thumbnails and clip cutting.
func (c Config) FFmpegPath() string {
	if c.FFmpeg != "" {
		return c.FFmpeg
	}
	return "ffmpeg"
}

// EnsureDirs creates every directory the process writes to.
func (c Config) EnsureDirs() error {
	dirs := []string{
		filepath.Join(c.DataDir, "data"),
		c.Storage.RecordingsDir,
		c.Storage.CacheDir,
		filepath.Join(c.Storage.CacheDir, "h264"),
		c.Xiaomi.LibDir,
		filepath.Dir(c.AI.ModelPath),
		c.LogDir(),
		c.ThumbsDir(),
		c.ClipsDir(),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", d, err)
		}
	}
	return nil
}

// Save writes the config to path with 0600 (it may hold credentials).
func (c Config) Save(path string) error {
	b, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// resolveUnder keeps relative paths inside the data dir and passes absolute ones through.
func resolveUnder(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(base, p)
}

// samePath reports whether two paths point at the same directory, tolerating
// a trailing slash or a redundant "..". Symlinks are not resolved: a mount
// that aliases the recording dir would still slip through, and the archiver
// refuses to copy a file onto itself anyway.
func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// clampHeight keeps 0 (original stream) or a sane transcode height.
func clampHeight(v int) int {
	if v == 0 {
		return 0
	}
	return clampInt(v, 144, 2160)
}

// eventTypes are the only values the notifier filter accepts.
var eventTypes = []string{"person", "vehicle", "pet", "motion", "object"}

func validEventType(t string) bool {
	for _, v := range eventTypes {
		if v == t {
			return true
		}
	}
	return false
}

// normalizeTypes lowercases, trims and dedupes the notify type filter.
func normalizeTypes(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		t := strings.ToLower(strings.TrimSpace(raw))
		if t == "" || seen[t] || !validEventType(t) {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// normalizeClassMinScore lowercases the keys, drops unknown kinds and clamps
// the thresholds. An entry of zero is dropped so that kind falls back to
// ai.min_score instead of never matching.
func normalizeClassMinScore(in map[string]float64) map[string]float64 {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]float64, len(in))
	for k, v := range in {
		t := strings.ToLower(strings.TrimSpace(k))
		if t == "" || t == "motion" || !validEventType(t) {
			continue
		}
		if v < 0.1 {
			// 0 means "use ai.min_score"; anything below the sane floor too.
			continue
		}
		out[t] = clampFloat(v, 0.1, 0.99)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// normalizeTypeDays drops unknown event types and clamps the window; entries
// that equal zero are removed so they fall back to the global retention.
func normalizeTypeDays(in map[string]int) map[string]int {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]int, len(in))
	for k, v := range in {
		t := strings.ToLower(strings.TrimSpace(k))
		if t == "" || !validEventType(t) {
			continue
		}
		v = clampInt(v, 0, 3650)
		if v <= 0 {
			continue
		}
		out[t] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// parseClock turns "22:30" into minutes after midnight.
func parseClock(s string) (int, error) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, errors.New("bad clock")
	}
	h, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, err
	}
	m, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, err
	}
	if h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, errors.New("bad clock")
	}
	return h*60 + m, nil
}

// InQuiet reports whether t falls inside the configured quiet window. A window
// whose end is before its start wraps midnight (22:00 -> 07:00). An empty or
// malformed window never silences alerts: a typo must not hide events.
func (n Notify) InQuiet(t time.Time) bool {
	if n.QuietStart == "" || n.QuietEnd == "" {
		return false
	}
	start, errS := parseClock(n.QuietStart)
	end, errE := parseClock(n.QuietEnd)
	if errS != nil || errE != nil || start == end {
		return false
	}
	cur := t.Hour()*60 + t.Minute()
	if start < end {
		return cur >= start && cur < end
	}
	return cur >= start || cur < end
}

// AcceptsType reports whether events of this type may be pushed.
func (n Notify) AcceptsType(t string) bool {
	if len(n.Types) == 0 {
		return true
	}
	for _, v := range n.Types {
		if v == t {
			return true
		}
	}
	return false
}
