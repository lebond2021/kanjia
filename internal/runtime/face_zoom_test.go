package runtime

import (
	"testing"

	"kanjia/internal/face"
)

func TestMapFaceLiftsACropBackIntoTheFrame(t *testing.T) {
	c := face.Face{
		Box:       face.Box{X: 10, Y: 20, W: 30, H: 40},
		Landmarks: [5][2]float64{{10, 20}, {20, 20}, {15, 30}, {10, 40}, {20, 40}},
	}
	got := mapFace(c, 100, 200, 2)
	if got.Box.X != 105 || got.Box.Y != 210 || got.Box.W != 15 || got.Box.H != 20 {
		t.Fatalf("box not mapped: %+v", got.Box)
	}
	if got.Landmarks[0][0] != 105 || got.Landmarks[0][1] != 210 {
		t.Fatalf("landmark not mapped: %+v", got.Landmarks[0])
	}
	if got.Landmarks[2][0] != 107.5 || got.Landmarks[2][1] != 215 {
		t.Fatalf("middle landmark not mapped: %+v", got.Landmarks[2])
	}
}

func TestMapFaceWithoutUpscaleOnlyShifts(t *testing.T) {
	c := face.Face{Box: face.Box{X: 4, Y: 6, W: 10, H: 12}}
	got := mapFace(c, 50, 60, 1)
	if got.Box.X != 54 || got.Box.Y != 66 || got.Box.W != 10 || got.Box.H != 12 {
		t.Fatalf("a 1:1 crop should only shift, got %+v", got.Box)
	}
}

func TestClampBoxKeepsTheOriginHonest(t *testing.T) {
	got := clampBox(face.Box{X: -10, Y: -20, W: 50, H: 60}, 100, 100)
	if got.X != 0 || got.Y != 0 || got.W != 40 || got.H != 40 {
		t.Fatalf("negative origin should shrink the box, got %+v", got)
	}
	got = clampBox(face.Box{X: 80, Y: 90, W: 50, H: 50}, 100, 100)
	if got.W != 20 || got.H != 10 {
		t.Fatalf("a box past the edge should be trimmed, got %+v", got)
	}
	if got.X != 80 || got.Y != 90 {
		t.Fatalf("origin must stay put, got %+v", got)
	}
}
