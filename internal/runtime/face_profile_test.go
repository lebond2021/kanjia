package runtime

import (
	"testing"
	"time"

	"kanjia/internal/decode"
	"kanjia/internal/face"
)

func frontalLandmarks(cx, cy float64) [5][2]float64 {
	return [5][2]float64{
		{cx - 20, cy - 12}, {cx + 20, cy - 12}, {cx, cy + 10},
		{cx - 14, cy + 24}, {cx + 14, cy + 24},
	}
}

// A profile aligns badly to the template, so its vector drifts towards whoever
// happens to share the pose. The gate has to name it rather than let it through.
func TestRejectReasonCatchesProfiles(t *testing.T) {
	rt, _, _, _ := archiveTestRuntime(t, false, 0)
	rt.cfg.Face.QualityMin = 0
	rt.cfg.Face.FrontalityMin = 0.4
	rt.cfg.Face.MinFacePx = 40

	w, h := 200, 200
	rgb := make([]byte, w*h*3)
	for i := range rgb {
		rgb[i] = 120
	}
	fr := decode.Frame{RGB: rgb, W: w, H: h, At: time.Now()}
	persons := []face.Box{{X: 20, Y: 20, W: 160, H: 170}}
	box := face.Box{X: 40, Y: 40, W: 120, H: 120}

	front := face.Candidate{Face: face.Face{Box: box, Score: 0.9, Landmarks: frontalLandmarks(100, 100)}}
	if why, _ := rejectReason(front, persons, fr, rt.faceGatesFor()); why != "" {
		t.Fatalf("frontal face rejected as %q", why)
	}

	// Nose pushed far to the right: a three-quarter turn.
	turned := face.Candidate{Face: face.Face{Box: box, Score: 0.9, Landmarks: [5][2]float64{
		{60, 88}, {100, 88}, {98, 110}, {66, 124}, {92, 124},
	}}}
	if why, q := rejectReason(turned, persons, fr, rt.faceGatesFor()); why != "side_face" {
		t.Fatalf("turned face gave %q (frontality %0.2f), want side_face", why, q.Frontality)
	}

	// Turning the gate off accepts it again: the floor is configuration, not a
	// hard-coded refusal.
	rt.cfg.Face.FrontalityMin = 0
	if why, _ := rejectReason(turned, persons, fr, rt.faceGatesFor()); why != "" {
		t.Fatalf("gate off, still rejected as %q", why)
	}
}
