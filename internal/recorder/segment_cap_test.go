package recorder

import (
	"testing"
	"time"

	"kanjia/internal/media"
)

// The time target is only honoured at a keyframe, so a camera that stops
// sending IDRs would grow one file until the disk filled. The byte ceiling is
// the only thing that bounds it.
func TestSegmentStopsAtTheByteCeiling(t *testing.T) {
	var closed []SegmentInfo
	opt := Options{Root: t.TempDir(), MaxSegmentBytes: 4096}
	opt.apply()
	opt.OnSegment = func(info SegmentInfo) { closed = append(closed, info) }

	r := NewRecorder(opt, "cam#1", "cam", "1")
	r.mode = ModeContinuous

	base := time.Now().UnixMicro()
	if err := r.Write(keyframeWithParams(base)); err != nil {
		t.Fatalf("open the first segment: %v", err)
	}
	first, _, ok := r.Segment()
	if !ok {
		t.Fatal("the keyframe did not open a segment")
	}

	// Keep feeding inter-frames. Nothing here is a keyframe, so the rotation
	// check (which only runs on keyframes) never fires; the cap must.
	payload := make([]byte, 900)
	for i := 1; i <= 20 && len(closed) == 0; i++ {
		f := media.Frame{
			Codec: media.CodecH264,
			PTS:   base + int64(i)*40_000,
			Data:  append([]byte{0, 0, 0, 1, 0x41, 0x9a}, payload...),
		}
		if err := r.Write(f); err != nil {
			t.Fatalf("write frame %d: %v", i, err)
		}
	}
	if len(closed) != 1 {
		t.Fatalf("closed segments = %d, want the file to be cut at the ceiling", len(closed))
	}
	if closed[0].Reason != "cap" {
		t.Fatalf("close reason = %q, want cap", closed[0].Reason)
	}
	if closed[0].Bytes <= 0 {
		t.Fatal("a segment closed at the ceiling must still be a valid file")
	}

	// The next keyframe starts the next file, and it is a different one.
	if err := r.Write(keyframeWithParams(base + 30_000_000)); err != nil {
		t.Fatalf("open the next segment: %v", err)
	}
	second, _, ok := r.Segment()
	if !ok {
		t.Fatal("the next keyframe did not open a segment")
	}
	if second == first {
		t.Fatalf("segment path did not change after the cap: %q", second)
	}
}

// A gap longer than GapLimit has to close the file exactly once and let the
// writer continue. The old writeFrame carried a duplicate gap check that used
// the public, locking Close; it was unreachable only because Write closes the
// gap first, so this test both pins the behaviour and fails if a second close
// path ever re-appears on the locked path.
func TestGapClosesOnceWithoutBlocking(t *testing.T) {
	closed := make(chan SegmentInfo, 4)
	opt := Options{Root: t.TempDir(), GapLimit: 15 * time.Second}
	opt.apply()
	opt.OnSegment = func(info SegmentInfo) { closed <- info }

	r := NewRecorder(opt, "cam#1", "cam", "1")
	r.mode = ModeContinuous

	base := time.Now().UnixMicro()
	if err := r.Write(keyframeWithParams(base)); err != nil {
		t.Fatalf("open the segment: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		// 60 s of silence, well past the 15 s gap limit.
		f := media.Frame{
			Codec: media.CodecH264,
			PTS:   base + 60_000_000,
			Data:  []byte{0, 0, 0, 1, 0x41, 0x9a, 0x00},
		}
		done <- r.Write(f)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("write after a gap: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Write blocked: a second close path took the recorder lock again")
	}

	select {
	case info := <-closed:
		if info.Reason != "gap" {
			t.Fatalf("close reason = %q, want gap", info.Reason)
		}
	case <-time.After(time.Second):
		t.Fatal("the gap did not close the segment")
	}
	select {
	case extra := <-closed:
		t.Fatalf("the gap closed a second segment: reason=%q path=%q", extra.Reason, extra.Path)
	case <-time.After(200 * time.Millisecond):
	}
}
