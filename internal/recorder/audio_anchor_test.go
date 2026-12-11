package recorder

import (
	"testing"
)

// A shared clock that happens to be more than five seconds apart is still a
// shared clock.
//
// The first placement rule treated "audio timestamp more than 5 s from the first
// video frame" as proof of a different clock and restarted the track at zero.
// Both tracks actually carry arrival time from the same host clock, so a slow
// decoder or a backed-up audio queue could push the first packet past that
// window and the whole segment would then claim its sound began with the
// picture. The window is now only wide enough to reject a foreign origin, and
// the measured offset is kept for the per-segment report (KJ-R16-001).
func TestLateAudioStillSharesTheVideoClock(t *testing.T) {
	opt := Options{Root: t.TempDir(), Audio: true}
	opt.apply()
	r := NewRecorder(opt, "cam#1", "cam", "1")

	base := int64(1_700_000_000_000_000)
	if err := r.Write(keyframeWithParams(base)); err != nil {
		t.Fatalf("write keyframe: %v", err)
	}
	if err := r.Write(audioFrame(base+8_000_000, 40)); err != nil {
		t.Fatalf("write late audio: %v", err)
	}
	// 8 s at 48 kHz is 384 000 ticks, plus the packet's own 20 ms.
	if want := uint64(384_000 + 960); r.seg.aDTS != want {
		t.Fatalf("audio dts = %d, want %d: late audio was rebased to the video origin", r.seg.aDTS, want)
	}
	if !r.seg.aAnchorKnown {
		t.Fatal("a shared clock 8 s apart was reported as a foreign origin")
	}
	if want := int64(8_000_000); r.seg.aAnchorUS != want {
		t.Fatalf("anchor = %d us, want %d", r.seg.aAnchorUS, want)
	}
}

// The opposite mistake must stay impossible: audio numbered from zero while the
// video carries wall-clock microseconds is a different origin, so the track is
// kept and the offset is declared unknown rather than invented.
func TestForeignClockOriginIsReportedUnknown(t *testing.T) {
	opt := Options{Root: t.TempDir(), Audio: true}
	opt.apply()
	r := NewRecorder(opt, "cam#1", "cam", "1")

	base := int64(1_700_000_000_000_000)
	if err := r.Write(keyframeWithParams(base)); err != nil {
		t.Fatalf("write keyframe: %v", err)
	}
	if err := r.Write(audioFrame(0, 40)); err != nil {
		t.Fatalf("write audio: %v", err)
	}
	if r.seg.aFrames != 1 {
		t.Fatalf("audio frames = %d, want 1", r.seg.aFrames)
	}
	if r.seg.aAnchorKnown {
		t.Fatal("an audio track starting at zero was reported as sharing the video clock")
	}
}
