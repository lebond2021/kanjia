package face

import (
	"math"
	"testing"
)

// A detection whose landmarks agree with each other — level eyes, nose between
// them and above the mouth — is what a face looks like, whatever the crop's
// edge energy says.
func TestGeometryRewardsAFaceShapedFace(t *testing.T) {
	f := Face{
		Box:   Box{X: 0, Y: 0, W: 100, H: 100},
		Score: 0.9,
		Landmarks: [5][2]float64{
			{35, 40}, {65, 40}, // eyes
			{50, 60},           // nose
			{45, 80}, {55, 80}, // mouth corners
		},
	}
	if g := geometry(f); g < 0.75 {
		t.Fatalf("a frontal face should score high, got %.3f", g)
	}
}

// A tilted head with the nose off to one side and the mouth above it is the
// shape of a texture that the detector mistook for a face.
func TestGeometryPunishesScrambledLandmarks(t *testing.T) {
	f := Face{
		Box:   Box{X: 0, Y: 0, W: 100, H: 100},
		Score: 0.9,
		Landmarks: [5][2]float64{
			{20, 20}, {60, 60}, // eyes on a 45° diagonal
			{10, 50},           // nose far left of them
			{60, 45}, {70, 50}, // mouth above the nose
		},
	}
	if g := geometry(f); g > 0.35 {
		t.Fatalf("scrambled landmarks should score low, got %.3f", g)
	}
}

func TestGeometryNeedsTwoEyes(t *testing.T) {
	f := Face{Box: Box{X: 0, Y: 0, W: 100, H: 100}, Landmarks: [5][2]float64{{10, 10}, {10.5, 10.5}}}
	if g := geometry(f); g != 0 {
		t.Fatalf("coincident eyes carry no geometry, got %.3f", g)
	}
	if g := geometry(Face{Landmarks: [5][2]float64{{0, 0}, {30, 0}}}); g != 0 {
		t.Fatalf("a zero box carries no geometry, got %.3f", g)
	}
}

// The whole point of the geometry term: a crop of fabric can have plenty of
// edge energy but no face-shaped landmarks, and it must not outrank a real face.
func TestGeometryKeepsFabricBelowAFace(t *testing.T) {
	fabric := Face{
		Box:   Box{X: 0, Y: 0, W: 100, H: 100},
		Score: 0.9,
		Landmarks: [5][2]float64{
			{10, 10}, {90, 20},
			{50, 50},
			{10, 90}, {90, 90},
		},
	}
	faceShape := Face{
		Box:   Box{X: 0, Y: 0, W: 100, H: 100},
		Score: 0.9,
		Landmarks: [5][2]float64{
			{35, 40}, {65, 40}, {50, 60}, {45, 80}, {55, 80},
		},
	}
	if geometry(fabric) >= geometry(faceShape) {
		t.Fatalf("fabric %.3f must score below a face %.3f", geometry(fabric), geometry(faceShape))
	}
	if math.Abs(geometry(faceShape)-0.8215) > 0.01 {
		t.Fatalf("the canonical face should sit near 0.82, got %.4f", geometry(faceShape))
	}
}
