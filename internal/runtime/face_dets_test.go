package runtime

import (
	"testing"

	"kanjia/internal/ai"
)

func TestNormalizeDetsScalesThumbnailPixels(t *testing.T) {
	dets := []ai.Detection{
		{Class: 0, Box: ai.Box{X: 320, Y: 240, W: 160, H: 400}},
	}
	got := normalizeDets(dets, 1280, 960)
	b := got[0].Box
	if b.X != 0.25 || b.Y != 0.25 || b.W != 0.125 || b.H != 0.4166666666666667 {
		t.Fatalf("box not scaled: %+v", b)
	}
	if dets[0].Box.X != 320 {
		t.Fatalf("input must not be modified, got %+v", dets[0].Box)
	}
}

func TestNormalizeDetsLeavesNormalizedBoxesAlone(t *testing.T) {
	dets := []ai.Detection{{Box: ai.Box{X: 0.1, Y: 0.2, W: 0.3, H: 0.4}}}
	got := normalizeDets(dets, 1280, 960)
	if got[0].Box.X != 0.1 || got[0].Box.H != 0.4 {
		t.Fatalf("normalized boxes should pass through, got %+v", got[0].Box)
	}
}

func TestNormalizeDetsHandlesMissingInput(t *testing.T) {
	if got := normalizeDets(nil, 1280, 960); len(got) != 0 {
		t.Fatalf("nil input should stay empty, got %v", got)
	}
	dets := []ai.Detection{{Box: ai.Box{X: 320, Y: 240, W: 160, H: 400}}}
	if got := normalizeDets(dets, 0, 0); got[0].Box.X != 320 {
		t.Fatalf("unknown frame size must not rescale, got %+v", got[0].Box)
	}
}
