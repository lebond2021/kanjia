package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"kanjia/internal/config"
)

// A partial PUT must leave every field it did not send untouched. This is the
// regression that zeroed retain_days and silently stopped motion detection.
func TestApplySettingsPatchNewFieldsPartial(t *testing.T) {
	base := config.Default()
	base.Storage.RetainDays = 14
	base.Storage.RecordingsDir = "/vol5/rec"
	base.Stream.LiveHeight = 1080
	base.HLS.SegmentSec = 4
	base.AI.EventGapSec = 33
	base.RTSP.Username = "kanjia"

	p := settingsPatch{LiveHeight: iptr(480)}
	got := applySettingsPatch(base, p)

	if got.Stream.LiveHeight != 480 {
		t.Fatalf("live height not applied: %d", got.Stream.LiveHeight)
	}
	if got.Storage.RetainDays != 14 || got.Storage.RecordingsDir != "/vol5/rec" {
		t.Fatalf("storage fields clobbered: %+v", got.Storage)
	}
	if got.HLS.SegmentSec != 4 || got.AI.EventGapSec != 33 {
		t.Fatalf("hls/ai fields clobbered: %+v %+v", got.HLS, got.AI)
	}
	if got.RTSP.Username != "kanjia" {
		t.Fatalf("rtsp username clobbered: %q", got.RTSP.Username)
	}
}

func TestApplySettingsPatchZeroNewFields(t *testing.T) {
	base := config.Default()
	base.Storage.RetainDays = 14
	base.Stream.PlaybackHeight = 720

	got := applySettingsPatch(base, settingsPatch{RetainDays: iptr(0), PlaybackHeight: iptr(0)})
	if got.Storage.RetainDays != 0 {
		t.Fatalf("explicit 0 for retain_days must win, got %d", got.Storage.RetainDays)
	}
	if got.Stream.PlaybackHeight != 0 {
		t.Fatalf("explicit 0 for playback height must win, got %d", got.Stream.PlaybackHeight)
	}
}

func TestSettingsDiffRedactsSecrets(t *testing.T) {
	before := config.Default()
	after := before
	after.RTSP.Password = "hunter2"
	after.MQTT.Password = "topsecret"
	after.Notify.WebhookSecret = "sign-this"
	after.Notify.SMTPPass = "mailpass"
	after.Storage.RetainDays = 7

	diff := settingsDiff(settingsFromForTest(before), settingsFromForTest(after))
	if len(diff) != 5 {
		t.Fatalf("want 5 changed keys, got %d: %v", len(diff), diff)
	}
	for _, k := range []string{"rtsp_password", "mqtt_password", "webhook_secret", "smtp_pass"} {
		pair, ok := diff[k]
		if !ok {
			t.Fatalf("%s missing from diff", k)
		}
		if pair[1] != "***" {
			t.Fatalf("%s leaked into the audit log: %v", k, pair[1])
		}
	}
	if diff["retain_days"] == [2]any{} {
		t.Fatal("retain_days change missing")
	}
}

func TestSettingsDiffEmpty(t *testing.T) {
	cfg := config.Default()
	if d := settingsDiff(settingsFromForTest(cfg), settingsFromForTest(cfg)); len(d) != 0 {
		t.Fatalf("identical configs must produce no diff: %v", d)
	}
}

func TestValidateStoragePaths(t *testing.T) {
	cfg := config.Default()
	cfg.Storage.RecordingsDir = "/"
	if err := validateStoragePaths(cfg); err == nil {
		t.Fatal("root as recordings dir must be rejected")
	}
	cfg = config.Default()
	cfg.Storage.CacheDir = "relative/cache"
	if err := validateStoragePaths(cfg); err == nil {
		t.Fatal("relative cache dir must be rejected")
	}
	cfg = config.Default()
	if err := validateStoragePaths(cfg); err != nil {
		t.Fatalf("defaults must pass: %v", err)
	}
}

// The payload tag names are the public API: a rename silently breaks the UI, so
// pin the ones the front-end reads.
func TestSettingsPayloadJSONTags(t *testing.T) {
	raw, err := json.Marshal(settingsPayload{})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		"recordings_dir", "cache_dir", "cache_limit_gb", "segment_sec", "retain_days",
		"event_retain_days", "water_percent", "min_free_gb",
		"motion_enabled", "motion_threshold", "motion_interval_ms", "motion_cooldown_sec", "motion_confirm_frames",
		"ai_enabled", "ai_min_score", "ai_fps", "ai_event_gap_sec", "ai_classes", "ai_class_min_score",
		"live_height", "live_codec", "playback_height",
		"hls_segment_sec", "hls_list_size", "hls_idle_sec",
		"rtsp_enabled", "rtsp_addr", "rtsp_username", "rtsp_password",
		"mqtt_enabled", "mqtt_broker", "mqtt_prefix", "mqtt_username", "mqtt_password",
		"webhook_url", "webhook_secret", "smtp_host", "smtp_port", "smtp_user", "smtp_pass",
		"smtp_from", "smtp_to", "data_dir",
	} {
		if !strings.Contains(string(raw), `"`+key+`"`) {
			t.Errorf("missing json tag %q", key)
		}
	}
}

func iptr(v int) *int { return &v }

func settingsFromForTest(c config.Config) settingsPayload {
	s := &Server{d: Deps{Cfg: c}}
	return s.settingsFrom(c)
}
