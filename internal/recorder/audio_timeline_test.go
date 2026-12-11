package recorder

import (
	"testing"
)

// Sound must sit on the video timeline, not on a timeline of its own.
//
// Both tracks used to be rebased to zero independently at segment open, so
// whatever the audio queue held at the boundary became a fixed offset for the
// whole segment: measured 1.3-2.5 s, different every segment, with no drift
// inside a segment (KJ-R16-001). A player then showed sound that did not belong
// to the picture beside it.
func TestAudioLandsOnTheVideoTimeline(t *testing.T) {
	opt := Options{Root: t.TempDir(), Audio: true}
	opt.apply()
	r := NewRecorder(opt, "cam#1", "cam", "1")

	base := int64(1_700_000_000_000_000)
	if err := r.Write(keyframeWithParams(base)); err != nil {
		t.Fatalf("write keyframe: %v", err)
	}
	if r.seg == nil || !r.seg.audioOn {
		t.Fatal("a segment with audio enabled must be open")
	}

	// A packet that ended before the segment's first frame belongs to the
	// previous segment and arrives first, as the queue drains it. Writing it
	// would shift this segment's sound backwards.
	if err := r.Write(audioFrame(base-200_000, 40)); err != nil {
		t.Fatalf("write stale audio: %v", err)
	}
	if r.seg.aFrames != 0 {
		t.Fatalf("stale audio was written: frames %d", r.seg.aFrames)
	}

	// Half a second of sound after the picture started: 0.5 s at 48 kHz is
	// 24 000 ticks, plus the packet's own 20 ms.
	if err := r.Write(audioFrame(base+500_000, 40)); err != nil {
		t.Fatalf("write audio: %v", err)
	}
	want := uint64(24_000 + 960)
	if r.seg.aDTS != want {
		t.Fatalf("audio dts = %d, want %d: sound was rebased instead of placed on the video timeline",
			r.seg.aDTS, want)
	}
}

// A source whose audio timestamps start at a different origin must not be
// mistaken for stale packets: the whole track would be dropped and the segment
// would play silent.
func TestAudioOnItsOwnClockIsKeptNotDropped(t *testing.T) {
	opt := Options{Root: t.TempDir(), Audio: true}
	opt.apply()
	r := NewRecorder(opt, "cam#1", "cam", "1")

	base := int64(1_700_000_000_000_000)
	if err := r.Write(keyframeWithParams(base)); err != nil {
		t.Fatalf("write keyframe: %v", err)
	}
	for i := 0; i < 3; i++ {
		if err := r.Write(audioFrame(int64(i)*20_000, 40)); err != nil {
			t.Fatalf("write audio %d: %v", i, err)
		}
	}
	if r.seg.aFrames != 3 {
		t.Fatalf("audio frames = %d, want 3: audio on its own clock was treated as stale",
			r.seg.aFrames)
	}
	if want := uint64(3 * 960); r.seg.aDTS != want {
		t.Fatalf("audio dts = %d, want %d", r.seg.aDTS, want)
	}
}

// The Xiaomi path carries no timestamps at all, so the accumulator has to keep
// working: an audio packet with PTS 0 must still advance by its own duration.
func TestAudioWithoutSourceTimestampsStillAdvances(t *testing.T) {
	opt := Options{Root: t.TempDir(), Audio: true}
	opt.apply()
	r := NewRecorder(opt, "cam#1", "cam", "1")

	base := int64(1_700_000_000_000_000)
	if err := r.Write(keyframeWithParams(base)); err != nil {
		t.Fatalf("write keyframe: %v", err)
	}
	for i := 0; i < 3; i++ {
		if err := r.Write(audioFrame(0, 40)); err != nil {
			t.Fatalf("write audio %d: %v", i, err)
		}
	}
	if want := uint64(3 * 960); r.seg.aDTS != want {
		t.Fatalf("audio dts = %d, want %d: a timestamp-less packet must advance by its duration",
			r.seg.aDTS, want)
	}
}
