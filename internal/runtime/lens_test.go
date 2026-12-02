package runtime

import (
	"testing"

	"kanjia/internal/config"
)

func TestParseLensOverridesEmpty(t *testing.T) {
	ov := ParseLensOverrides("")
	if !ov.MotionEnabled() || !ov.AIEnabled() {
		t.Fatal("empty blob must inherit both switches")
	}
	if len(ov.Exclude) != 0 {
		t.Fatalf("empty blob must have no zones, got %v", ov.Exclude)
	}
}

func TestParseLensOverridesGarbage(t *testing.T) {
	ov := ParseLensOverrides("{not json")
	if !ov.MotionEnabled() || !ov.AIEnabled() {
		t.Fatal("garbage blob must fall back to inheritance")
	}
}

func TestParseLensOverridesValues(t *testing.T) {
	blob := `{"exclude":[[0,0,0.25,0.125]],"motion":{"enabled":false,"threshold":0.2,"cooldown_sec":45},"ai":{"enabled":true},"future_key":1}`
	ov := ParseLensOverrides(blob)
	if ov.MotionEnabled() {
		t.Fatal("motion switch should be off")
	}
	if !ov.AIEnabled() {
		t.Fatal("ai switch should be on")
	}
	if ov.Motion.Threshold == nil || *ov.Motion.Threshold != 0.2 {
		t.Fatalf("threshold not decoded: %v", ov.Motion.Threshold)
	}
	if ov.Motion.CooldownSec == nil || *ov.Motion.CooldownSec != 45 {
		t.Fatalf("cooldown not decoded: %v", ov.Motion.CooldownSec)
	}
	if len(ov.Exclude) != 1 || ov.Exclude[0][2] != 0.25 {
		t.Fatalf("zones not decoded: %v", ov.Exclude)
	}
}

func TestParseLensOverridesCapsZonesAtEight(t *testing.T) {
	blob := `{"exclude":[[0,0,0.1,0.1],[0,0,0.1,0.1],[0,0,0.1,0.1],[0,0,0.1,0.1],[0,0,0.1,0.1],[0,0,0.1,0.1],[0,0,0.1,0.1],[0,0,0.1,0.1],[0,0,0.1,0.1]]}`
	ov := ParseLensOverrides(blob)
	if len(ov.Exclude) != 8 {
		t.Fatalf("want 8 zones, got %d", len(ov.Exclude))
	}
}

func TestEffectiveLensGlobalAndOverride(t *testing.T) {
	cfg := config.Default()
	cfg.Motion.Threshold = 0.12
	cfg.Motion.CooldownSec = 30
	r := &Runtime{cfg: cfg}

	th, cd, src := r.EffectiveLens("")
	if th != 0.12 || cd != 30 || src != "global" {
		t.Fatalf("global case: %v %v %v", th, cd, src)
	}

	th, cd, src = r.EffectiveLens(`{"motion":{"threshold":0.3,"cooldown_sec":5}}`)
	if th != 0.3 || cd != 5 || src != "lens" {
		t.Fatalf("override case: %v %v %v", th, cd, src)
	}

	// Out-of-range values are clamped, not rejected, so a hand-edited config
	// cannot make the detector useless.
	th, _, _ = r.EffectiveLens(`{"motion":{"threshold":9}}`)
	if th != 0.5 {
		t.Fatalf("threshold not clamped: %v", th)
	}
}
