package runtime

import (
	"testing"
	"time"

	"kanjia/internal/ai"
	"kanjia/internal/motion"
)

func det(class int, x, y, w, h float64) ai.Detection {
	return ai.Detection{Class: class, Label: ai.Label(class), Score: 0.8,
		Box: ai.Box{X: x, Y: y, W: w, H: h}}
}

// TestStaticFilterSuppressesRepeatedBox reproduces the red lantern by the gate:
// the same box shows up again and again over hours and must stop producing
// events, while a box that appears once is left alone.
func TestStaticFilterSuppressesRepeatedBox(t *testing.T) {
	f := &staticFilter{}
	lantern := det(0, 0.88, 0.36, 0.06, 0.11)
	start := time.Now().UnixMilli()

	// Repeated sightings within a few minutes are still reported: a person can
	// legitimately stand in one place for a while.
	for i := 0; i < 3; i++ {
		got := f.observe([]ai.Detection{lantern}, start+int64(i)*2*time.Minute.Milliseconds())
		if len(got) != 1 {
			t.Fatalf("sighting %d was suppressed too early", i)
		}
	}
	// Once the spot has been seen four times across more than the minimum span,
	// it is scenery.
	got := f.observe([]ai.Detection{lantern}, start+25*time.Minute.Milliseconds())
	if len(got) != 0 {
		t.Fatalf("repeated static box was kept: %+v", got)
	}
	// And it stays suppressed on later frames.
	got = f.observe([]ai.Detection{lantern}, start+40*time.Minute.Milliseconds())
	if len(got) != 0 {
		t.Fatal("static box came back")
	}
}

// TestStaticFilterKeepsMovingBoxes makes sure normal traffic is untouched.
func TestStaticFilterKeepsMovingBoxes(t *testing.T) {
	f := &staticFilter{}
	now := time.Now().UnixMilli()
	boxes := []ai.Box{
		{X: 0.10, Y: 0.60, W: 0.08, H: 0.20},
		{X: 0.35, Y: 0.55, W: 0.08, H: 0.22},
		{X: 0.60, Y: 0.50, W: 0.10, H: 0.25},
		{X: 0.20, Y: 0.40, W: 0.12, H: 0.30},
		{X: 0.75, Y: 0.45, W: 0.09, H: 0.24},
	}
	for i, b := range boxes {
		at := now + int64(i)*time.Hour.Milliseconds()
		got := f.observe([]ai.Detection{{Class: 0, Score: 0.7, Box: b}}, at)
		if len(got) != 1 {
			t.Fatalf("moving box %d was suppressed", i)
		}
	}
}

// TestStaticFilterSeparatesKinds keeps a pet spot from swallowing a person who
// happens to pass through the same patch of floor.
func TestStaticFilterSeparatesKinds(t *testing.T) {
	f := &staticFilter{}
	now := time.Now().UnixMilli()
	box := ai.Box{X: 0.4, Y: 0.4, W: 0.2, H: 0.3}
	for i := 0; i < 6; i++ {
		f.observe([]ai.Detection{det(0, box.X, box.Y, box.W, box.H)}, now+int64(i)*10*time.Minute.Milliseconds())
	}
	got := f.observe([]ai.Detection{det(16, box.X, box.Y, box.W, box.H)}, now+70*time.Minute.Milliseconds())
	if len(got) != 1 {
		t.Fatal("a pet in a person's spot was suppressed")
	}
}

// TestGateMovedDropsStillBoxes is the exclusion-zone half: a detection whose
// cells did not move — because nothing happened there, or because the user
// excluded that area — must not become an event.
func TestGateMovedDropsStillBoxes(t *testing.T) {
	// Only the bottom-left cell (row 15, col 0) moved.
	moved := bitsOf(15*motion.GridN + 0)
	dets := []ai.Detection{
		det(0, 0.90, 0.10, 0.05, 0.10), // top right: still
		det(0, 0.00, 0.90, 0.10, 0.10), // bottom left: moved
	}
	got := gateMoved(dets, moved, 0, true)
	if len(got) != 1 {
		t.Fatalf("gate kept %d detections, want 1", len(got))
	}
	if got[0].Box.Y < 0.5 {
		t.Fatalf("kept the wrong detection: %+v", got[0])
	}
}

func TestGateMovedDisabledWithoutMotion(t *testing.T) {
	dets := []ai.Detection{det(0, 0.9, 0.1, 0.05, 0.1)}
	if got := gateMoved(dets, motion.Bits{}, 0, false); len(got) != 1 {
		t.Fatal("gate must be a no-op when motion is off")
	}
}

// TestGateMovedDropsBoxInsideZone covers the reported case: the operator masked
// the road, a car drives through it, and something else in the frame moved. The
// car's box lies in the masked band, so it must not become an event even though
// moved is non-zero.
func TestGateMovedDropsBoxInsideZone(t *testing.T) {
	// Rows 2..4 masked (three full-width bands), like the yard's road.
	var mask uint64
	for y := 2; y <= 4; y++ {
		for x := 0; x < 8; x++ {
			mask |= uint64(1) << uint(y*8+x)
		}
	}
	// Something moved in the top row, outside the zone (row 0, col 4).
	moved := bitsOf(4)
	car := det(2, 0.30, 0.28, 0.30, 0.12)  // inside the masked band
	tree := det(0, 0.30, 0.02, 0.10, 0.10) // outside it, on the moved cell
	got := gateMoved([]ai.Detection{car, tree}, moved, mask, true)
	if len(got) != 1 || got[0].Box.Y > 0.2 {
		t.Fatalf("kept %+v, want only the detection outside the zone", got)
	}
}

// TestGateMovedDropsMostlyMaskedBox is the boundary case: a box straddles the
// edge of the zone. Half or more of it inside means the object is the scenery
// the operator excluded.
func TestGateMovedDropsMostlyMaskedBox(t *testing.T) {
	var mask uint64
	for y := 4; y <= 7; y++ {
		for x := 0; x < 8; x++ {
			mask |= uint64(1) << uint(y*8+x)
		}
	}
	moved := bitsOf(3)
	// Rows 3..5: one row outside, two inside → 2/3 masked.
	straddle := det(0, 0.30, 0.40, 0.10, 0.25)
	got := gateMoved([]ai.Detection{straddle}, moved, mask, true)
	if len(got) != 0 {
		t.Fatalf("kept a mostly-masked box: %+v", got)
	}
}

// TestGateMovedDropsEverythingWhenOnlyZonesMoved is the loophole that made the
// zones look broken: with the gate running, moved == 0 means every changed cell
// was excluded, so nothing may be reported.
func TestGateMovedDropsEverythingWhenOnlyZonesMoved(t *testing.T) {
	dets := []ai.Detection{det(2, 0.30, 0.30, 0.20, 0.10)}
	if got := gateMoved(dets, motion.Bits{}, 0xff, true); len(got) != 0 {
		t.Fatalf("gate let %d detections through with no movement outside the zone", len(got))
	}
}

// TestSameSpotToleratesJitter uses the real numbers the red lantern produced in
// one evening: the same object came back with IoU ~0.72, which the first version
// of this filter (IoU ≥ 0.85) read as five different objects.
func TestSameSpotToleratesJitter(t *testing.T) {
	a := ai.Box{X: 0.1111, Y: 0.4175, W: 0.0726, H: 0.1525}
	b := ai.Box{X: 0.1251, Y: 0.4302, W: 0.0577, H: 0.1395}
	if iouBox(a, b) >= 0.85 {
		t.Skip("boxes are no longer jittered this much")
	}
	if !sameSpot(a, b) {
		t.Fatalf("jittered lantern boxes did not match: iou %.3f", iouBox(a, b))
	}
	// A different object on the other side of the frame must not match.
	far := ai.Box{X: 0.80, Y: 0.35, W: 0.06, H: 0.12}
	if sameSpot(a, far) {
		t.Fatal("distant box matched the lantern")
	}
	// A person twice as wide in the same spot is a different thing.
	wide := ai.Box{X: 0.10, Y: 0.42, W: 0.16, H: 0.15}
	if sameSpot(a, wide) {
		t.Fatal("a much wider box matched")
	}
}
