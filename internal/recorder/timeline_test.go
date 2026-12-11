package recorder

import (
	"testing"
	"time"
)

// continuousRecorder opens a segment on the first keyframe and keeps writing.
func continuousRecorder(t *testing.T) *Recorder {
	t.Helper()
	opt := Options{Root: t.TempDir()}
	opt.apply()
	return NewRecorder(opt, "cam#1", "cam", "1")
}

// A camera that hands frames over in bursts must not stretch its timeline.
//
// Four frames arrive together every 200 ms (a TCP camera does exactly this).
// The earlier code replaced every delta below 10 ms with the 66.7 ms nominal
// frame time, so 61 s of wall time became 107 s of declared video while the
// audio track — which uses the packet's own sample count — stayed at 52 s.
// That is KJ-R14-002: the picture and the sound drifted apart by ~55 s.
func TestBurstyFramesKeepTheirRealDuration(t *testing.T) {
	r := continuousRecorder(t)
	const bursts, perBurst, gapUS = 25, 4, 200_000
	base := time.Now().UnixMicro()
	if err := r.Write(keyframeWithParams(base)); err != nil {
		t.Fatalf("write keyframe: %v", err)
	}
	for b := 0; b < bursts; b++ {
		for i := 0; i < perBurst; i++ {
			if b == 0 && i == 0 {
				continue // the keyframe above is this instant
			}
			pts := base + int64(b*gapUS+i*1_000) // 1 ms apart inside the burst
			if err := r.Write(frame(pts, false, 4000)); err != nil {
				t.Fatalf("write: %v", err)
			}
		}
	}
	if r.seg == nil {
		t.Fatal("a continuous recorder must have a segment open")
	}
	// The last frame is (bursts-1)*gapUS + (perBurst-1) ms after the first, so
	// the declared timeline has to match that, not the inflated one.
	want := float64((bursts-1)*gapUS+(perBurst-1)*1_000) / 1e6
	got := float64(r.seg.dts) / float64(Timescale)
	if got < want-0.1 || got > want+0.2 {
		t.Fatalf("declared timeline = %.3fs, want about %.3fs: a burst is not a long frame", got, want)
	}
}

// A repeated timestamp is one instant, not a frame's worth of time.
func TestDuplicateTimestampAddsNoTime(t *testing.T) {
	r := continuousRecorder(t)
	base := time.Now().UnixMicro()
	if err := r.Write(keyframeWithParams(base)); err != nil {
		t.Fatalf("write keyframe: %v", err)
	}
	for i := 1; i < 3; i++ {
		if err := r.Write(frame(base+int64(i)*40_000, false, 4000)); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	before := r.seg.dts
	// The same frame twice, as a GOP replay plus a live dispatch would deliver.
	if err := r.Write(frame(base+2*40_000, false, 4000)); err != nil {
		t.Fatalf("write: %v", err)
	}
	if d := r.seg.dts - before; d > 10 {
		t.Fatalf("a duplicate timestamp advanced the timeline by %d ticks, want at most a few", d)
	}
}
