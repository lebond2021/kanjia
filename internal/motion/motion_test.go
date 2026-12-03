package motion

import (
	"math/bits"
	"testing"
	"time"
)

func grayFrame(w, h int, value byte) []byte {
	buf := make([]byte, w*h)
	for i := range buf {
		buf[i] = value
	}
	return buf
}

// paint fills a rectangle of the frame with a value, in pixel coordinates.
func paint(buf []byte, w int, x0, y0, x1, y1 int, value byte) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			buf[y*w+x] = value
		}
	}
}

func TestCellsAveragesBlocks(t *testing.T) {
	w, h := 64, 36
	buf := grayFrame(w, h, 100)
	// Brighten the left half: cells in columns 0-7 must rise, the rest stay.
	paint(buf, w, 0, 0, w/2, h, 200)
	g := Cells(buf, w, h)
	if g[0] < 190 || g[7] < 190 {
		t.Fatalf("left cells = %v, want ~200", g[:8])
	}
	if g[8] != 100 || g[gridCells-1] != 100 {
		t.Fatalf("right cells = %v/%v, want 100", g[8], g[gridCells-1])
	}
	// A frame that is smaller than advertised must not panic.
	if Cells([]byte{1}, 10, 10) != (Grid{}) {
		t.Fatal("short buffer should give an empty grid")
	}
}

func TestCellsNoticesAPersonSizedChange(t *testing.T) {
	w, h := 160, 90
	base := grayFrame(w, h, 110)
	// A 38x22 blob is a person a few metres out; at 16x16 it covers about a
	// quarter of one cell, which is exactly the resolution the 8x8 grid lacked.
	moved := grayFrame(w, h, 110)
	paint(moved, w, 60, 40, 98, 62, 30)
	gb, gm := Cells(base, w, h), Cells(moved, w, h)
	changed := 0
	for i := 0; i < gridCells; i++ {
		d := int(gb[i]) - int(gm[i])
		if d < 0 {
			d = -d
		}
		if d >= 10 {
			changed++
		}
	}
	if changed == 0 {
		t.Fatal("a dark blob covering two cells produced no change")
	}
	// The old hash metric ignored this: every cell in the blob still sits on
	// the same side of the frame average, so no bit flipped.
	if bits.OnesCount64(Hash(base, w, h)^Hash(moved, w, h)) != 0 {
		t.Log("hash metric also moved; the point is that cells does too")
	}
}

func TestUpdateConfirmAndCooldown(t *testing.T) {
	d := New(Config{Threshold: 0.1, ConfirmFrames: 2, Cooldown: time.Minute, MinLuma: 1, MinDelta: 10})
	now := time.Unix(0, 0)

	base := Grid{}
	changed := Grid{}
	for i := range changed {
		changed[i] = 200
	}
	if fired, _ := d.Update(base, 100, now); fired {
		t.Fatal("first frame must not fire")
	}
	if fired, _ := d.Update(base, 100, now.Add(time.Second)); fired {
		t.Fatal("unchanged frame must not fire")
	}
	if fired, _ := d.Update(changed, 100, now.Add(2*time.Second)); fired {
		t.Fatal("fired before confirmation")
	}
	fired, score := d.Update(base, 100, now.Add(3*time.Second))
	if !fired {
		t.Fatal("expected an event after confirmation")
	}
	if score < 0.9 {
		t.Fatalf("score = %v, want near 1", score)
	}
	if fired, _ := d.Update(changed, 100, now.Add(4*time.Second)); fired {
		t.Fatal("cooldown did not suppress")
	}
}

func TestUpdateIgnoresSmallDrift(t *testing.T) {
	d := New(Config{Threshold: 0.05, ConfirmFrames: 1, Cooldown: time.Second, MinLuma: 1, MinDelta: 12})
	now := time.Unix(0, 0)
	base := Grid{}
	drift := Grid{}
	for i := range drift {
		drift[i] = 8 // below MinDelta: sensor noise, not movement
	}
	fired, score := d.Update(base, 100, now)
	if fired || score != 0 {
		t.Fatalf("first frame fired=%v score=%v", fired, score)
	}
	if fired, score := d.Update(drift, 100, now.Add(time.Second)); fired {
		t.Fatalf("noise fired with score %v", score)
	}
}

func TestUpdateIgnoresDarkFrames(t *testing.T) {
	d := New(Config{Threshold: 0.1, ConfirmFrames: 1, Cooldown: time.Second, MinLuma: 18, MinDelta: 10})
	now := time.Unix(0, 0)
	base := Grid{}
	full := Grid{}
	for i := range full {
		full[i] = 200
	}
	d.Update(base, 100, now)
	if fired, _ := d.Update(full, 5, now.Add(time.Second)); fired {
		t.Fatal("dark frame must not trigger motion")
	}
}

func TestMaskLeavesDenominatorAlone(t *testing.T) {
	// Excluding 63 of the 64 zone cells leaves four detector cells watched
	// (each zone cell covers 2x2). One of them moving is then a quarter of the
	// watched area, not 1/256 of the frame: the threshold applies to what is
	// left, so blanking most of the picture does not make the rest blind.
	d := New(Config{Threshold: 0.2, ConfirmFrames: 1, Cooldown: time.Second, MinLuma: 1, MinDelta: 10})
	d.SetMask(^uint64(0) &^ 1)
	now := time.Unix(0, 0)
	base := Grid{}
	moved := Grid{}
	moved[0] = 120
	d.Update(base, 100, now)
	fired, score := d.Update(moved, 100, now.Add(time.Second))
	if !fired || score < 0.24 || score > 0.26 {
		t.Fatalf("fired=%v score=%v, want one of four watched cells", fired, score)
	}
	// A cell inside the masked area must not count at all. Cell 2 sits in zone
	// column 1, which the mask covers. It is set on top of the previous frame so
	// the only difference is the masked cell itself.
	maskedMove := moved
	maskedMove[2] = 120
	if fired, score := d.Update(maskedMove, 100, now.Add(2*time.Second)); fired || score != 0 {
		t.Fatalf("masked cell moved: fired=%v score=%v", fired, score)
	}
}

func TestSetMaskForgetsPreviousFrame(t *testing.T) {
	d := New(Default())
	d.SetMask(0)
	base := Grid{}
	d.Update(base, 100, time.Unix(0, 0))
	d.SetMask(1)
	// After a mask change there is no previous frame to compare against, so the
	// next update must be a no-op instead of firing on the mask edge.
	if fired, score := d.Update(base, 100, time.Unix(1, 0)); fired || score != 0 {
		t.Fatalf("fired=%v score=%v after mask change", fired, score)
	}
}

func TestZoneMaskAndMaskedHash(t *testing.T) {
	mask := ZoneMask([][4]float64{{0, 0, 0.25, 0.25}})
	if mask == 0 {
		t.Fatal("mask is empty")
	}
	// Top-left block is bit 0.
	if mask&1 == 0 {
		t.Fatal("top-left block should be excluded")
	}
	if MaskedHash(^uint64(0), mask) != ^mask {
		t.Fatal("masked hash kept excluded bits")
	}
}

func TestLuma(t *testing.T) {
	if got := Luma([]byte{0, 100, 200}); got < 99 || got > 101 {
		t.Fatalf("luma = %v, want ~100", got)
	}
	if Luma(nil) != 0 {
		t.Fatal("empty frame should have zero luma")
	}
}
