package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"

	"kanjia/internal/config"
)

// settingsPayload is the runtime-tunable subset exposed to the UI.
type settingsPayload struct {
	SegmentSec      int    `json:"segment_sec"`
	RecordMode      string `json:"record_mode"`
	RetainDays      int    `json:"retain_days"`
	EventRetainDays int    `json:"event_retain_days"`
	// EventRetainByType overrides event_retain_days per type; 0 means inherit.
	EventRetainByType map[string]int `json:"event_retain_by_type"`
	WaterPercent      int            `json:"water_percent"`
	MinFreeGB         int            `json:"min_free_gb"`
	RecordingsDir     string         `json:"recordings_dir"`
	ArchiveDir        string         `json:"archive_dir"`
	ArchiveAfterDays  int            `json:"archive_after_days"`
	ArchiveMove       bool           `json:"archive_move"`
	Audio             bool           `json:"audio"`
	CacheDir          string         `json:"cache_dir"`
	CacheLimitGB      int            `json:"cache_limit_gb"`
	MotionEnabled     bool           `json:"motion_enabled"`
	Threshold         float64        `json:"motion_threshold"`
	IntervalMs        int            `json:"motion_interval_ms"`
	CooldownSec       int            `json:"motion_cooldown_sec"`
	ConfirmFrames     int            `json:"motion_confirm_frames"`
	AIEnabled         bool           `json:"ai_enabled"`
	MinScore          float64        `json:"ai_min_score"`
	AIFPS             float64        `json:"ai_fps"`
	AIEventGapSec     int            `json:"ai_event_gap_sec"`
	AIProvider        string         `json:"ai_provider"`
	AIThreads         int            `json:"ai_threads"`
	AIOpenVINODev     string         `json:"ai_openvino_device"`
	AIClasses         []int          `json:"ai_classes"`
	// AIClassMinScore is the per-kind detector threshold: a cat is far smaller
	// than a car, so one global cut either misses pets or floods on lanterns.
	AIClassMinScore map[string]float64 `json:"ai_class_min_score"`
	LiveHeight      int                `json:"live_height"`
	LiveCodec       string             `json:"live_codec"`
	PlaybackHeight  int                `json:"playback_height"`
	HLSSegmentSec   int                `json:"hls_segment_sec"`
	HLSListSize     int                `json:"hls_list_size"`
	HLSIdleSec      int                `json:"hls_idle_sec"`
	RTSPEnabled     bool               `json:"rtsp_enabled"`
	RTSPAddr        string             `json:"rtsp_addr"`
	RTSPUsername    string             `json:"rtsp_username"`
	RTSPPassword    string             `json:"rtsp_password"`
	MQTTEnabled     bool               `json:"mqtt_enabled"`
	MQTTBroker      string             `json:"mqtt_broker"`
	MQTTPrefix      string             `json:"mqtt_prefix"`
	MQTTUsername    string             `json:"mqtt_username"`
	MQTTPassword    string             `json:"mqtt_password"`
	WebhookURL      string             `json:"webhook_url"`
	WebhookSecret   string             `json:"webhook_secret"`
	// Push channels for operational alerts; see runtime/alerts.go.
	NtfyURL        string `json:"ntfy_url"`
	NtfyToken      string `json:"ntfy_token"`
	TelegramToken  string `json:"telegram_token"`
	TelegramChatID string `json:"telegram_chat_id"`
	SMTPHost       string `json:"smtp_host"`
	SMTPPort       int    `json:"smtp_port"`
	SMTPUser       string `json:"smtp_user"`
	SMTPPass       string `json:"smtp_pass"`
	SMTPFrom       string `json:"smtp_from"`
	SMTPTo         string `json:"smtp_to"`
	SMTPTLS        bool   `json:"smtp_tls"`
	Encoder        string `json:"encoder"`

	NotifyEnabled     bool     `json:"notify_enabled"`
	MailEnabled       bool     `json:"mail_enabled"`
	NotifyTypes       []string `json:"notify_types"`
	NotifyMinScore    float64  `json:"notify_min_score"`
	NotifyQuietStart  string   `json:"notify_quiet_start"`
	NotifyQuietEnd    string   `json:"notify_quiet_end"`
	NotifyCooldownSec int      `json:"notify_cooldown_sec"`

	FaceEnabled     bool     `json:"face_enabled"`
	FaceMinScore    float64  `json:"face_min_score"`
	FaceThreshold   float64  `json:"face_match_threshold"`
	FaceMargin      float64  `json:"face_match_margin"`
	FaceMinFacePx   float64  `json:"face_min_face_px"`
	FaceCooldownSec int      `json:"face_cooldown_sec"`
	FaceKeepUnknown bool     `json:"face_keep_unknown"`
	NotifyPersons   []string `json:"notify_persons"`

	// Read-only context for the UI.
	DataDir string `json:"data_dir"`
}

// settingsPatch is the same set with every field optional. A PATCH-style body
// must not reset fields the caller never mentioned: sending only webhook_url
// used to zero out retain_days, which silently disabled retention.
type settingsPatch struct {
	SegmentSec        *int            `json:"segment_sec"`
	RecordMode        *string         `json:"record_mode"`
	RetainDays        *int            `json:"retain_days"`
	EventRetainDays   *int            `json:"event_retain_days"`
	EventRetainByType *map[string]int `json:"event_retain_by_type"`
	WaterPercent      *int            `json:"water_percent"`
	MinFreeGB         *int            `json:"min_free_gb"`
	RecordingsDir     *string         `json:"recordings_dir"`
	ArchiveDir        *string         `json:"archive_dir"`
	ArchiveAfterDays  *int            `json:"archive_after_days"`
	ArchiveMove       *bool           `json:"archive_move"`
	Audio             *bool           `json:"audio"`
	CacheDir          *string         `json:"cache_dir"`
	CacheLimitGB      *int            `json:"cache_limit_gb"`
	MotionEnabled     *bool           `json:"motion_enabled"`
	Threshold         *float64        `json:"motion_threshold"`
	IntervalMs        *int            `json:"motion_interval_ms"`
	CooldownSec       *int            `json:"motion_cooldown_sec"`
	ConfirmFrames     *int            `json:"motion_confirm_frames"`
	AIEnabled         *bool           `json:"ai_enabled"`
	MinScore          *float64        `json:"ai_min_score"`
	AIFPS             *float64        `json:"ai_fps"`
	AIEventGapSec     *int            `json:"ai_event_gap_sec"`
	AIProvider        *string         `json:"ai_provider"`
	AIThreads         *int            `json:"ai_threads"`
	AIOpenVINODev     *string         `json:"ai_openvino_device"`
	AIClasses         *[]int          `json:"ai_classes"`
	// AIClassMinScore replaces the whole map: send {} to fall back to
	// ai_min_score for every kind.
	AIClassMinScore *map[string]float64 `json:"ai_class_min_score"`
	LiveHeight      *int                `json:"live_height"`
	LiveCodec       *string             `json:"live_codec"`
	PlaybackHeight  *int                `json:"playback_height"`
	HLSSegmentSec   *int                `json:"hls_segment_sec"`
	HLSListSize     *int                `json:"hls_list_size"`
	HLSIdleSec      *int                `json:"hls_idle_sec"`
	RTSPEnabled     *bool               `json:"rtsp_enabled"`
	RTSPAddr        *string             `json:"rtsp_addr"`
	RTSPUsername    *string             `json:"rtsp_username"`
	RTSPPassword    *string             `json:"rtsp_password"`
	MQTTEnabled     *bool               `json:"mqtt_enabled"`
	MQTTBroker      *string             `json:"mqtt_broker"`
	MQTTPrefix      *string             `json:"mqtt_prefix"`
	MQTTUsername    *string             `json:"mqtt_username"`
	MQTTPassword    *string             `json:"mqtt_password"`
	WebhookURL      *string             `json:"webhook_url"`
	WebhookSecret   *string             `json:"webhook_secret"`
	NtfyURL         *string             `json:"ntfy_url"`
	NtfyToken       *string             `json:"ntfy_token"`
	TelegramToken   *string             `json:"telegram_token"`
	TelegramChatID  *string             `json:"telegram_chat_id"`
	SMTPHost        *string             `json:"smtp_host"`
	SMTPPort        *int                `json:"smtp_port"`
	SMTPUser        *string             `json:"smtp_user"`
	SMTPPass        *string             `json:"smtp_pass"`
	SMTPFrom        *string             `json:"smtp_from"`
	SMTPTo          *string             `json:"smtp_to"`
	SMTPTLS         *bool               `json:"smtp_tls"`
	Encoder         *string             `json:"encoder"`

	NotifyEnabled     *bool     `json:"notify_enabled"`
	MailEnabled       *bool     `json:"mail_enabled"`
	NotifyTypes       *[]string `json:"notify_types"`
	NotifyMinScore    *float64  `json:"notify_min_score"`
	NotifyQuietStart  *string   `json:"notify_quiet_start"`
	NotifyQuietEnd    *string   `json:"notify_quiet_end"`
	NotifyCooldownSec *int      `json:"notify_cooldown_sec"`

	FaceEnabled     *bool     `json:"face_enabled"`
	FaceMinScore    *float64  `json:"face_min_score"`
	FaceThreshold   *float64  `json:"face_match_threshold"`
	FaceMargin      *float64  `json:"face_match_margin"`
	FaceMinFacePx   *float64  `json:"face_min_face_px"`
	FaceCooldownSec *int      `json:"face_cooldown_sec"`
	FaceKeepUnknown *bool     `json:"face_keep_unknown"`
	NotifyPersons   *[]string `json:"notify_persons"`
}

func (s *Server) settingsFrom(cfg config.Config) settingsPayload {
	classes := cfg.AI.Classes
	if classes == nil {
		classes = []int{}
	}
	notifyTypes := cfg.Notify.Types
	if notifyTypes == nil {
		notifyTypes = []string{}
	}
	return settingsPayload{
		SegmentSec:        cfg.Storage.SegmentSec,
		RecordMode:        cfg.Storage.RecordMode,
		RetainDays:        cfg.Storage.RetainDays,
		EventRetainDays:   cfg.Storage.EventRetainDays,
		EventRetainByType: cfg.Storage.EventRetainByType,
		WaterPercent:      cfg.Storage.WaterPercent,
		MinFreeGB:         cfg.Storage.MinFreeGB,
		RecordingsDir:     cfg.Storage.RecordingsDir,
		ArchiveDir:        cfg.Storage.ArchiveDir,
		ArchiveAfterDays:  cfg.Storage.ArchiveAfterDays,
		ArchiveMove:       cfg.Storage.ArchiveMove,
		Audio:             cfg.Storage.Audio,
		CacheDir:          cfg.Storage.CacheDir,
		CacheLimitGB:      cfg.Storage.CacheLimitGB,
		MotionEnabled:     cfg.Motion.Enabled,
		Threshold:         cfg.Motion.Threshold,
		IntervalMs:        cfg.Motion.IntervalMs,
		CooldownSec:       cfg.Motion.CooldownSec,
		ConfirmFrames:     cfg.Motion.ConfirmFrames,
		AIEnabled:         cfg.AI.Enabled,
		MinScore:          cfg.AI.MinScore,
		AIFPS:             cfg.AI.FPS,
		AIEventGapSec:     cfg.AI.EventGapSec,
		AIProvider:        cfg.AI.Provider,
		AIThreads:         cfg.AI.Threads,
		AIOpenVINODev:     cfg.AI.OpenVINODevice,
		AIClasses:         classes,
		AIClassMinScore:   cfg.AI.ClassMinScore,
		LiveHeight:        cfg.Stream.LiveHeight,
		LiveCodec:         cfg.Stream.LiveCodec,
		PlaybackHeight:    cfg.Stream.PlaybackHeight,
		HLSSegmentSec:     cfg.HLS.SegmentSec,
		HLSListSize:       cfg.HLS.ListSize,
		HLSIdleSec:        cfg.HLS.IdleSec,
		RTSPEnabled:       cfg.RTSP.Enabled,
		RTSPAddr:          cfg.RTSP.Addr,
		RTSPUsername:      cfg.RTSP.Username,
		RTSPPassword:      cfg.RTSP.Password,
		MQTTEnabled:       cfg.MQTT.Enabled,
		MQTTBroker:        cfg.MQTT.Broker,
		MQTTPrefix:        cfg.MQTT.Prefix,
		MQTTUsername:      cfg.MQTT.Username,
		MQTTPassword:      cfg.MQTT.Password,
		WebhookURL:        cfg.Notify.WebhookURL,
		WebhookSecret:     cfg.Notify.WebhookSecret,
		NtfyURL:           cfg.Notify.NtfyURL,
		NtfyToken:         cfg.Notify.NtfyToken,
		TelegramToken:     cfg.Notify.TelegramToken,
		TelegramChatID:    cfg.Notify.TelegramChatID,
		SMTPHost:          cfg.Notify.SMTPHost,
		SMTPPort:          cfg.Notify.SMTPPort,
		SMTPUser:          cfg.Notify.SMTPUser,
		SMTPPass:          cfg.Notify.SMTPPass,
		SMTPFrom:          cfg.Notify.SMTPFrom,
		SMTPTo:            cfg.Notify.SMTPTo,
		SMTPTLS:           cfg.Notify.SMTPTLS,
		Encoder:           cfg.Stream.Encoder,

		NotifyEnabled:     cfg.Notify.Enabled,
		MailEnabled:       cfg.Notify.MailEnabled,
		NotifyTypes:       notifyTypes,
		NotifyMinScore:    cfg.Notify.MinScore,
		NotifyQuietStart:  cfg.Notify.QuietStart,
		NotifyQuietEnd:    cfg.Notify.QuietEnd,
		NotifyCooldownSec: cfg.Notify.CooldownSec,

		FaceEnabled:     cfg.Face.Enabled,
		FaceMinScore:    cfg.Face.MinScore,
		FaceThreshold:   cfg.Face.MatchThreshold,
		FaceMargin:      cfg.Face.MatchMargin,
		FaceMinFacePx:   cfg.Face.MinFacePx,
		FaceCooldownSec: cfg.Face.CooldownSec,
		FaceKeepUnknown: cfg.Face.KeepUnknown,
		NotifyPersons:   notifyPersons(cfg.Notify.Persons),

		DataDir: cfg.DataDir,
	}
}

// notifyPersons keeps the JSON shape stable ([] instead of null).
func notifyPersons(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// applySettingsPatch returns cfg with only the fields present in p replaced.
func applySettingsPatch(cfg config.Config, p settingsPatch) config.Config {
	setInt := func(dst *int, v *int) {
		if v != nil {
			*dst = *v
		}
	}
	setBool := func(dst *bool, v *bool) {
		if v != nil {
			*dst = *v
		}
	}
	setFloat := func(dst *float64, v *float64) {
		if v != nil {
			*dst = *v
		}
	}
	setString := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}

	setInt(&cfg.Storage.SegmentSec, p.SegmentSec)
	// The value is checked by config.Validate, which turns a bad mode into a
	// 400 before anything is written.
	if p.RecordMode != nil && *p.RecordMode != "" {
		cfg.Storage.RecordMode = *p.RecordMode
	}
	setInt(&cfg.Storage.RetainDays, p.RetainDays)
	setInt(&cfg.Storage.EventRetainDays, p.EventRetainDays)
	if p.EventRetainByType != nil {
		m := make(map[string]int, len(*p.EventRetainByType))
		for k, v := range *p.EventRetainByType {
			if v > 0 {
				m[k] = v
			}
		}
		cfg.Storage.EventRetainByType = m
	}
	setInt(&cfg.Storage.WaterPercent, p.WaterPercent)
	setInt(&cfg.Storage.MinFreeGB, p.MinFreeGB)
	setString(&cfg.Storage.RecordingsDir, p.RecordingsDir)
	setString(&cfg.Storage.ArchiveDir, p.ArchiveDir)
	setInt(&cfg.Storage.ArchiveAfterDays, p.ArchiveAfterDays)
	setBool(&cfg.Storage.ArchiveMove, p.ArchiveMove)
	setBool(&cfg.Storage.Audio, p.Audio)
	setString(&cfg.Storage.CacheDir, p.CacheDir)
	setInt(&cfg.Storage.CacheLimitGB, p.CacheLimitGB)
	setBool(&cfg.Motion.Enabled, p.MotionEnabled)
	setFloat(&cfg.Motion.Threshold, p.Threshold)
	setInt(&cfg.Motion.IntervalMs, p.IntervalMs)
	setInt(&cfg.Motion.CooldownSec, p.CooldownSec)
	setInt(&cfg.Motion.ConfirmFrames, p.ConfirmFrames)
	setBool(&cfg.AI.Enabled, p.AIEnabled)
	setFloat(&cfg.AI.MinScore, p.MinScore)
	if p.AIClassMinScore != nil {
		cfg.AI.ClassMinScore = *p.AIClassMinScore
	}
	setFloat(&cfg.AI.FPS, p.AIFPS)
	setInt(&cfg.AI.EventGapSec, p.AIEventGapSec)
	setString(&cfg.AI.Provider, p.AIProvider)
	setInt(&cfg.AI.Threads, p.AIThreads)
	setString(&cfg.AI.OpenVINODevice, p.AIOpenVINODev)
	if p.AIClasses != nil {
		cfg.AI.Classes = append([]int(nil), (*p.AIClasses)...)
	}
	setInt(&cfg.Stream.LiveHeight, p.LiveHeight)
	setString(&cfg.Stream.LiveCodec, p.LiveCodec)
	setInt(&cfg.Stream.PlaybackHeight, p.PlaybackHeight)
	setInt(&cfg.HLS.SegmentSec, p.HLSSegmentSec)
	setInt(&cfg.HLS.ListSize, p.HLSListSize)
	setInt(&cfg.HLS.IdleSec, p.HLSIdleSec)
	setBool(&cfg.RTSP.Enabled, p.RTSPEnabled)
	setString(&cfg.RTSP.Addr, p.RTSPAddr)
	setString(&cfg.RTSP.Username, p.RTSPUsername)
	setString(&cfg.RTSP.Password, p.RTSPPassword)
	setBool(&cfg.MQTT.Enabled, p.MQTTEnabled)
	setString(&cfg.MQTT.Broker, p.MQTTBroker)
	setString(&cfg.MQTT.Prefix, p.MQTTPrefix)
	setString(&cfg.MQTT.Username, p.MQTTUsername)
	setString(&cfg.MQTT.Password, p.MQTTPassword)
	setString(&cfg.Notify.WebhookURL, p.WebhookURL)
	setString(&cfg.Notify.WebhookSecret, p.WebhookSecret)
	setString(&cfg.Notify.NtfyURL, p.NtfyURL)
	setString(&cfg.Notify.NtfyToken, p.NtfyToken)
	setString(&cfg.Notify.TelegramToken, p.TelegramToken)
	setString(&cfg.Notify.TelegramChatID, p.TelegramChatID)
	setString(&cfg.Notify.SMTPHost, p.SMTPHost)
	setInt(&cfg.Notify.SMTPPort, p.SMTPPort)
	setString(&cfg.Notify.SMTPUser, p.SMTPUser)
	setString(&cfg.Notify.SMTPPass, p.SMTPPass)
	setString(&cfg.Notify.SMTPFrom, p.SMTPFrom)
	setString(&cfg.Notify.SMTPTo, p.SMTPTo)
	setBool(&cfg.Notify.SMTPTLS, p.SMTPTLS)
	setString(&cfg.Stream.Encoder, p.Encoder)
	setBool(&cfg.Notify.Enabled, p.NotifyEnabled)
	setBool(&cfg.Notify.MailEnabled, p.MailEnabled)
	if p.NotifyTypes != nil {
		cfg.Notify.Types = append([]string(nil), (*p.NotifyTypes)...)
	}
	setFloat(&cfg.Notify.MinScore, p.NotifyMinScore)
	setString(&cfg.Notify.QuietStart, p.NotifyQuietStart)
	setString(&cfg.Notify.QuietEnd, p.NotifyQuietEnd)
	setInt(&cfg.Notify.CooldownSec, p.NotifyCooldownSec)
	setBool(&cfg.Face.Enabled, p.FaceEnabled)
	setFloat(&cfg.Face.MinScore, p.FaceMinScore)
	setFloat(&cfg.Face.MatchThreshold, p.FaceThreshold)
	setFloat(&cfg.Face.MatchMargin, p.FaceMargin)
	setFloat(&cfg.Face.MinFacePx, p.FaceMinFacePx)
	setInt(&cfg.Face.CooldownSec, p.FaceCooldownSec)
	setBool(&cfg.Face.KeepUnknown, p.FaceKeepUnknown)
	if p.NotifyPersons != nil {
		cfg.Notify.Persons = append([]string(nil), (*p.NotifyPersons)...)
	}
	return cfg
}

// handleGetSettings returns the tunable settings plus where they live.
func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.settingsFrom(s.d.Cfg))
}

// redactedKeys never leave the process in an audit detail.
var redactedKeys = map[string]bool{
	"rtsp_password":  true,
	"mqtt_password":  true,
	"webhook_secret": true,
	"smtp_pass":      true,
}

// settingsDiff reports which keys actually changed, with secrets masked. The
// audit trail used to be empty, which is why a silent "everything became zero"
// save was impossible to attribute afterwards.
func settingsDiff(before, after settingsPayload) map[string][2]any {
	b, _ := json.Marshal(before)
	a, _ := json.Marshal(after)
	var bm, am map[string]any
	_ = json.Unmarshal(b, &bm)
	_ = json.Unmarshal(a, &am)
	out := map[string][2]any{}
	keys := make([]string, 0, len(am))
	for k := range am {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if k == "data_dir" {
			continue
		}
		if fmt.Sprint(bm[k]) == fmt.Sprint(am[k]) {
			continue
		}
		if redactedKeys[k] {
			out[k] = [2]any{"***", "***"}
			continue
		}
		out[k] = [2]any{bm[k], am[k]}
	}
	return out
}

// handlePutSettings persists a partial update. Every field is optional; the
// daemon restarts afterwards because camera sessions are owned by the MIoT
// library and cannot be reopened safely inside a running process.
func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var body settingsPatch
	if err := decodeJSON(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	cfg := applySettingsPatch(s.d.Cfg, body)

	// Reject out-of-range input instead of clamping it. Clamping a body full of
	// zeros is what turned "disable webhook" into "threshold 0.02, fps 0.1".
	if err := cfg.Validate(); err != nil {
		var ve *config.ValidationError
		if errors.As(err, &ve) {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":  "settings rejected",
				"code":   "invalid_setting",
				"fields": ve.Fields,
			})
			return
		}
		writeErr(w, err)
		return
	}
	if err := validateStoragePaths(cfg); err != nil {
		var ve *config.ValidationError
		if errors.As(err, &ve) {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":  "settings rejected",
				"code":   "invalid_setting",
				"fields": ve.Fields,
			})
			return
		}
		writeErr(w, err)
		return
	}

	path := s.d.CfgPath
	if path == "" {
		writeErr(w, errBadRequest("config path unknown"))
		return
	}
	before := s.settingsFrom(s.d.Cfg)
	changed := settingsDiff(before, s.settingsFrom(cfg))
	if err := cfg.Save(path); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.d.Live.ApplyConfig(r.Context(), cfg); err != nil {
		writeErr(w, err)
		return
	}
	s.d.Cfg = cfg
	detail := ""
	if len(changed) > 0 {
		if b, err := json.Marshal(map[string]any{"changed": changed}); err == nil {
			detail = string(b)
		}
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "settings.update", detail, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	resp := map[string]any{
		"ok":             true,
		"restart_needed": true,
		"settings":       s.settingsFrom(cfg),
	}
	if len(changed) > 0 {
		resp["changed"] = changed
	}
	writeJSON(w, http.StatusOK, resp)
}

// validateStoragePaths proves the recording and cache directories are usable.
func validateStoragePaths(cfg config.Config) error {
	var fields []config.FieldError
	for _, t := range []struct {
		name string
		path string
	}{
		{"recordings_dir", cfg.Storage.RecordingsDir},
		{"cache_dir", cfg.Storage.CacheDir},
	} {
		if t.path == "" {
			// Empty means "let finalize() pick the default under data_dir"; the
			// UI always sends a concrete path, but a hand-written PUT may not.
			continue
		}
		if _, ok := cleanPath(t.path); !ok {
			fields = append(fields, config.FieldError{Field: t.name, Message: "必须是绝对路径，且不能是 /"})
			continue
		}
		if _, err := statDir(t.path); err != nil {
			if err := ensureDir(t.path); err != nil {
				fields = append(fields, config.FieldError{Field: t.name, Message: "目录不存在且无法创建：" + err.Error()})
				continue
			}
		}
		if err := probeWritable(t.path); err != nil {
			fields = append(fields, config.FieldError{Field: t.name, Message: "目录不可写：" + err.Error()})
		}
	}
	if len(fields) == 0 {
		return nil
	}
	return &config.ValidationError{Fields: fields}
}
