package config

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestValidateAcceptsDefaults(t *testing.T) {
	c := Default()
	if err := c.Validate(); err != nil {
		t.Fatalf("default config should validate: %v", err)
	}
}

func TestValidateRejectsOutOfRange(t *testing.T) {
	c := Default()
	c.Storage.SegmentSec = 10   // below 60
	c.Storage.RetainDays = -1   // below 0
	c.Storage.WaterPercent = 20 // below 50
	c.Motion.Threshold = 0.9    // above 0.5
	c.AI.MinScore = 0.01        // below 0.1
	c.AI.Classes = []int{0, 99} // 99 is not a COCO class
	c.AI.FPS = 40               // above 10
	err := c.Validate()
	if err == nil {
		t.Fatal("expected validation error")
	}
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("want ValidationError, got %T", err)
	}
	if len(ve.Fields) < 5 {
		t.Fatalf("want at least 5 field errors, got %d: %+v", len(ve.Fields), ve.Fields)
	}
	for _, f := range ve.Fields {
		if f.Field == "" || f.Message == "" {
			t.Fatalf("incomplete field error: %+v", f)
		}
	}
}

func TestValidatePathsMustBeAbsolute(t *testing.T) {
	c := Default()
	c.Storage.RecordingsDir = "data/recordings"
	if err := c.Validate(); err == nil {
		t.Fatal("relative recordings_dir should be rejected")
	}
	c = Default()
	c.Storage.RecordingsDir = filepath.Join(string(filepath.Separator), "vol5", "rec")
	if err := c.Validate(); err != nil {
		t.Fatalf("absolute path should pass: %v", err)
	}
}

func TestStreamDefaultsAndClamp(t *testing.T) {
	c := Default()
	if c.Stream.LiveCodec != "h264" || c.Stream.LiveHeight != 720 || c.Stream.PlaybackHeight != 720 {
		t.Fatalf("unexpected stream defaults: %+v", c.Stream)
	}
	if c.HLS.SegmentSec != 2 || c.HLS.ListSize != 6 || c.HLS.IdleSec != 30 {
		t.Fatalf("unexpected hls defaults: %+v", c.HLS)
	}
	c.Stream.LiveHeight = 9 
	c.HLS.SegmentSec = 99
	c.AI.EventGapSec = -5
	c.finalize()
	if c.Stream.LiveHeight != 0 && c.Stream.LiveHeight < 144 {
		t.Fatalf("live height not clamped: %d", c.Stream.LiveHeight)
	}
	if c.HLS.SegmentSec > 10 {
		t.Fatalf("hls segment not clamped: %d", c.HLS.SegmentSec)
	}
	if c.AI.EventGapSec < 0 {
		t.Fatalf("event gap not clamped: %d", c.AI.EventGapSec)
	}
}

func TestLiveCodecRejectsUnknown(t *testing.T) {
	c := Default()
	c.Stream.LiveCodec = "av1"
	if err := c.Validate(); err == nil {
		t.Fatal("unknown live_codec should be rejected")
	}
}
