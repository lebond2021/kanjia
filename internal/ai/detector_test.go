package ai

import (
	"math"
	"testing"
)

func TestLabelAndKind(t *testing.T) {
	if got := Label(0); got != "person" {
		t.Fatalf("Label(0) = %q", got)
	}
	if got := Label(999); got != "object" {
		t.Fatalf("Label(999) = %q", got)
	}
	if Kind(0) != "person" || Kind(2) != "vehicle" || Kind(16) != "pet" {
		t.Fatalf("unexpected kinds: %s %s %s", Kind(0), Kind(2), Kind(16))
	}
	if Interesting(56) { // chair
		t.Fatal("chair should not be interesting")
	}
}

func TestIoU(t *testing.T) {
	a := Box{X: 0, Y: 0, W: 0.5, H: 0.5}
	b := Box{X: 0.25, Y: 0.25, W: 0.5, H: 0.5}
	got := IoU(a, b)
	if math.Abs(got-1.0/7.0) > 1e-9 {
		t.Fatalf("IoU = %v, want 1/7", got)
	}
	if IoU(a, Box{X: 2, Y: 2, W: 1, H: 1}) != 0 {
		t.Fatal("disjoint boxes should have IoU 0")
	}
}

func TestNMSDropsOverlap(t *testing.T) {
	dets := []Detection{
		{Class: 0, Score: 0.5, Box: Box{X: 0.1, Y: 0.1, W: 0.2, H: 0.2}},
		{Class: 0, Score: 0.9, Box: Box{X: 0.11, Y: 0.11, W: 0.2, H: 0.2}},
		{Class: 0, Score: 0.8, Box: Box{X: 0.7, Y: 0.7, W: 0.2, H: 0.2}},
	}
	kept := NMS(dets, 0.45)
	if len(kept) != 2 {
		t.Fatalf("kept %d detections, want 2", len(kept))
	}
	if kept[0].Score != 0.9 {
		t.Fatalf("first kept score = %v, want 0.9", kept[0].Score)
	}
}

// syntheticRaw builds an output tensor with one anchor filled in.
func syntheticRaw(anchor int, cx, cy, w, h float32, class int, score float32) []float32 {
	const stride = 8400
	raw := make([]float32, 84*stride)
	raw[anchor] = cx
	raw[stride+anchor] = cy
	raw[2*stride+anchor] = w
	raw[3*stride+anchor] = h
	raw[(4+class)*stride+anchor] = score
	return raw
}

func TestDecode(t *testing.T) {
	d := &Detector{opt: Options{Size: 640, MinScore: 0.4, MaxItems: 64}}
	raw := syntheticRaw(0, 320, 320, 64, 128, 0, 0.91)
	raw2 := syntheticRaw(1, 100, 100, 32, 32, 2, 0.55) // car, below threshold? 0.55 > 0.4
	for i := range raw2 {
		if raw2[i] != 0 {
			raw[i] = raw2[i]
		}
	}
	// A class outside the allowlist must be dropped.
	raw3 := syntheticRaw(2, 500, 500, 40, 40, 56, 0.99) // chair
	for i := range raw3 {
		if raw3[i] != 0 {
			raw[i] = raw3[i]
		}
	}
	d.opt.Classes = DefaultClasses()

	got := d.decode(raw, 640)
	if len(got) != 2 {
		t.Fatalf("decode returned %d detections, want 2: %+v", len(got), got)
	}
	if got[0].Label != "person" || got[0].Class != 0 {
		t.Fatalf("first detection = %+v", got[0])
	}
	if math.Abs(got[0].Box.W-64.0/640) > 1e-6 || math.Abs(got[0].Box.H-128.0/640) > 1e-6 {
		t.Fatalf("box = %+v", got[0].Box)
	}
	if got[1].Label != "car" {
		t.Fatalf("second detection = %+v", got[1])
	}
}

func TestDecodeThreshold(t *testing.T) {
	d := &Detector{opt: Options{MinScore: 0.5, MaxItems: 8}}
	raw := syntheticRaw(0, 320, 320, 64, 64, 0, 0.49)
	if got := d.decode(raw, 640); len(got) != 0 {
		t.Fatalf("expected no detections, got %+v", got)
	}
}

// TestDecodePerKindThreshold pins the reason per-kind thresholds exist: a cat
// is a handful of pixels and scores lower than a person, so one global cut
// either floods on lanterns or never sees the cat.
func TestDecodePerKindThreshold(t *testing.T) {
	d := &Detector{opt: Options{MinScore: 0.5, MaxItems: 8,
		PerKind: map[string]float64{"person": 0.45, "pet": 0.30, "vehicle": 0.6}}}

	pet := syntheticRaw(0, 300, 300, 40, 40, 16, 0.35)
	if got := d.decode(pet, 640); len(got) != 1 || got[0].Label != "dog" {
		t.Fatalf("dog at 0.35 should pass the pet threshold: %+v", got)
	}

	person := syntheticRaw(0, 300, 300, 40, 120, 0, 0.42)
	if got := d.decode(person, 640); len(got) != 0 {
		t.Fatalf("person at 0.42 is below 0.45: %+v", got)
	}

	car := syntheticRaw(0, 300, 300, 200, 120, 2, 0.55)
	if got := d.decode(car, 640); len(got) != 0 {
		t.Fatalf("car at 0.55 is below the vehicle threshold: %+v", got)
	}

	// A kind without an entry falls back to MinScore: class 56 (chair) is
	// "object", so 0.55 clears the global 0.5.
	chair := syntheticRaw(0, 300, 300, 40, 40, 56, 0.55)
	if got := d.decode(chair, 640); len(got) != 1 {
		t.Fatalf("object at 0.55 should pass the global threshold: %+v", got)
	}
}
