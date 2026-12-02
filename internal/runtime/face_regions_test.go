package runtime

import (
	"testing"

	"kanjia/internal/ai"
)

// A normalized YOLO box (0..1) must be scaled to pixels before cropping, or the
// crop lands in the top-left corner and face detection never sees anyone.
func TestPersonRegionsScalesNormalizedBoxes(t *testing.T) {
	dets := []ai.Detection{{Class: 0, Label: "person", Score: 0.5,
		Box: ai.Box{X: 0.40, Y: 0.20, W: 0.10, H: 0.30}}}
	got := personRegions(dets, 960, 960)
	if len(got) != 1 {
		t.Fatalf("want 1 region, got %d", len(got))
	}
	b := got[0]
	// 0.40*960 = 384 wide-ish start; the padded box must stay near the person.
	if b.X < 330 || b.X > 390 {
		t.Fatalf("region x = %.1f, want around 384", b.X)
	}
	if b.Y < 95 || b.Y > 125 {
		t.Fatalf("region y = %.1f, want around 109 (192 minus head padding)", b.Y)
	}
	if b.W < 180 || b.W > 220 || b.H < 400 || b.H > 440 {
		t.Fatalf("region size = %.1fx%.1f, want roughly 200x423 (96x288 plus padding)", b.W, b.H)
	}
}

// Pixel boxes (already absolute) must be left alone.
func TestPersonRegionsKeepsPixelBoxes(t *testing.T) {
	dets := []ai.Detection{{Class: 0, Label: "person", Score: 0.9,
		Box: ai.Box{X: 100, Y: 50, W: 200, H: 400}}}
	got := personRegions(dets, 960, 960)
	if len(got) != 1 {
		t.Fatalf("want 1 region, got %d", len(got))
	}
	if got[0].X < 15 || got[0].X > 45 {
		t.Fatalf("region x = %.1f, want near 28 (100 minus padding)", got[0].X)
	}
}

func TestPersonRegionsSkipsNonPersonAndTiny(t *testing.T) {
	dets := []ai.Detection{
		{Class: 2, Label: "car", Score: 0.9, Box: ai.Box{X: 0.1, Y: 0.1, W: 0.5, H: 0.5}},
		{Class: 0, Label: "person", Score: 0.4, Box: ai.Box{X: 0.01, Y: 0.01, W: 0.01, H: 0.01}},
	}
	if got := personRegions(dets, 960, 960); len(got) != 0 {
		t.Fatalf("want no regions, got %v", got)
	}
}
