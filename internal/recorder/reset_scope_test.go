package recorder

import (
	"sync"
	"testing"
	"time"
)

// A reconnect belongs to one camera. The manager used to close every recorder
// when any single camera's upstream reset, so one flaky camera cut the segment
// of every other camera on the box and left a gap in recordings that had
// nothing wrong with them.
func TestResetLensLeavesOtherCamerasAlone(t *testing.T) {
	var mu sync.Mutex
	var closed []string
	opt := Options{Root: t.TempDir()}
	opt.apply()
	opt.OnSegment = func(info SegmentInfo) {
		mu.Lock()
		closed = append(closed, info.Lens)
		mu.Unlock()
	}
	m := NewManager(opt)

	base := time.Now().UnixMicro()
	for _, lens := range []string{"camA#1", "camB#1"} {
		f := keyframeWithParams(base)
		f.Lens = lens
		m.Write(f)
	}

	m.mu.Lock()
	_, hasA := m.recs["camA#1"]
	_, hasB := m.recs["camB#1"]
	m.mu.Unlock()
	if !hasA || !hasB {
		t.Fatalf("both lenses must have a recorder, got A=%v B=%v", hasA, hasB)
	}

	m.ResetLens("camA#1")

	mu.Lock()
	got := append([]string(nil), closed...)
	mu.Unlock()
	if len(got) != 1 || got[0] != "camA#1" {
		t.Fatalf("closed segments = %v, want only camA#1", got)
	}

	// camB still has its segment open, so the next frame keeps appending
	// instead of starting a new file.
	m.mu.Lock()
	b := m.recs["camB#1"]
	m.mu.Unlock()
	if b == nil {
		t.Fatal("camB lost its recorder")
	}
	if _, _, ok := b.Segment(); !ok {
		t.Fatal("camB lost its open segment")
	}
}
