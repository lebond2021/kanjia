package decode

import "testing"

// The decoder references earlier pictures, so a dropped packet mid-GOP poisons
// everything after it until the next keyframe. Write must therefore skip the
// rest of that GOP instead of feeding it garbage.
func TestWriteSkipsToTheNextKeyframe(t *testing.T) {
	e := New(Options{})
	for i := 0; i < cap(e.in); i++ {
		e.Write([]byte{0, 0, 0, 1, 0x41}, false)
	}
	if len(e.in) != cap(e.in) {
		t.Fatalf("queue holds %d, want %d", len(e.in), cap(e.in))
	}

	// This one overflows: the GOP is now marked as damaged.
	e.Write([]byte{0, 0, 0, 1, 0x41}, false)
	if !e.skipping {
		t.Fatal("overflow did not mark the GOP as damaged")
	}
	if e.GapDrops() != 1 {
		t.Fatalf("gap drops = %d, want 1", e.GapDrops())
	}

	// Non-keyframes are refused until the queue has room again.
	<-e.in
	e.Write([]byte{0, 0, 0, 1, 0x41}, false)
	if e.skipping != true {
		t.Fatal("a non-keyframe ended the skip")
	}
	if len(e.in) != cap(e.in)-1 {
		t.Fatalf("queue holds %d, want %d", len(e.in), cap(e.in)-1)
	}

	// A keyframe resumes decoding.
	e.Write([]byte{0, 0, 0, 1, 0x65}, true)
	if e.skipping {
		t.Fatal("keyframe did not end the skip")
	}
	if len(e.in) != cap(e.in) {
		t.Fatalf("keyframe not queued: %d", len(e.in))
	}
}

func TestGapDropsStartsAtZero(t *testing.T) {
	e := New(Options{})
	if e.GapDrops() != 0 {
		t.Fatalf("fresh extractor reports %d gap drops", e.GapDrops())
	}
}
