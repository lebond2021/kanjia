package httpapi

import (
	"encoding/json"
	"testing"

	"kanjia/internal/config"
)

// A partial PUT must leave untouched fields alone. Sending only webhook_url used
// to reset retain_days to 0, which silently switched retention off.
func TestApplySettingsPatchPartial(t *testing.T) {
	base := config.Default()
	base.Storage.RetainDays = 10
	base.Storage.SegmentSec = 300
	base.Motion.Threshold = 0.12
	base.AI.Enabled = true
	base.Notify.WebhookURL = "https://old.example/hook"

	empty := ""
	got := applySettingsPatch(base, settingsPatch{WebhookURL: &empty})

	if got.Notify.WebhookURL != "" {
		t.Fatalf("webhook_url = %q, want empty", got.Notify.WebhookURL)
	}
	if got.Storage.RetainDays != 10 {
		t.Fatalf("retain_days = %d, want 10 (partial update must not zero it)", got.Storage.RetainDays)
	}
	if got.Storage.SegmentSec != 300 {
		t.Fatalf("segment_sec = %d, want 300", got.Storage.SegmentSec)
	}
	if got.Motion.Threshold != 0.12 {
		t.Fatalf("motion threshold = %v, want 0.12", got.Motion.Threshold)
	}
	if !got.AI.Enabled {
		t.Fatal("ai_enabled flipped to false by a partial update")
	}
}

func TestApplySettingsPatchExplicitZero(t *testing.T) {
	base := config.Default()
	base.Storage.RetainDays = 15

	zero := 0
	got := applySettingsPatch(base, settingsPatch{RetainDays: &zero})
	if got.Storage.RetainDays != 0 {
		t.Fatalf("retain_days = %d, want 0 (explicit zero must be honoured)", got.Storage.RetainDays)
	}
}

func TestApplySettingsPatchFull(t *testing.T) {
	base := config.Default()
	seg, retain, evRetain := 600, 30, 7
	on := true
	off := false
	th := 0.2
	broker := "tcp://10.0.0.9:1883"

	got := applySettingsPatch(base, settingsPatch{
		SegmentSec:      &seg,
		RetainDays:      &retain,
		EventRetainDays: &evRetain,
		MotionEnabled:   &on,
		Threshold:       &th,
		MQTTEnabled:     &off,
		MQTTBroker:      &broker,
	})

	if got.Storage.SegmentSec != 600 || got.Storage.RetainDays != 30 || got.Storage.EventRetainDays != 7 {
		t.Fatalf("storage not applied: %+v", got.Storage)
	}
	if !got.Motion.Enabled || got.Motion.Threshold != 0.2 {
		t.Fatalf("motion not applied: %+v", got.Motion)
	}
	if got.MQTT.Enabled || got.MQTT.Broker != broker {
		t.Fatalf("mqtt not applied: %+v", got.MQTT)
	}
}

// The JSON tags are the public contract used by the web UI; renaming one here
// silently breaks the settings page.
func TestSettingsPatchJSONTags(t *testing.T) {
	var p settingsPatch
	if err := json.Unmarshal([]byte(`{"motion_threshold":0.3,"retain_days":5}`), &p); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if p.Threshold == nil || *p.Threshold != 0.3 {
		t.Fatalf("motion_threshold not bound: %+v", p.Threshold)
	}
	if p.RetainDays == nil || *p.RetainDays != 5 {
		t.Fatalf("retain_days not bound: %+v", p.RetainDays)
	}
}
