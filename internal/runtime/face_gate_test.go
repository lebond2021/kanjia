package runtime

import (
	"testing"

	"kanjia/internal/face"
)

// The picker used to be full of people from the television while nobody in the
// room was ever stored. Both halves of that came from measuring the box in crop
// coordinates: upscaling a 40 px "person" made a 12 px face look like 48 px,
// and real faces were rejected for scoring 0.70-0.78 against a 0.80 floor.
func TestGoodCandidateMeasuresFramePixels(t *testing.T) {
	tv := face.Candidate{Face: face.Face{Score: 0.86, Box: face.Box{X: 100, Y: 240, W: 12, H: 15}}}
	if goodCandidate(tv, 960, 960, candidateMinSidePx) {
		t.Fatal("a 12 px face on the TV must not become a candidate")
	}

	// Measured on this camera: a person in the room gives a 34-82 px face.
	for _, box := range []face.Box{
		{X: 300, Y: 400, W: 42, H: 50},
		{X: 280, Y: 400, W: 34, H: 42},
		{X: 400, Y: 410, W: 65, H: 82},
	} {
		c := face.Candidate{Face: face.Face{Score: 0.71, Box: box}}
		if !goodCandidate(c, 960, 960, candidateMinSidePx) {
			t.Fatalf("a %gx%g px face at 0.71 must be kept", box.W, box.H)
		}
	}

	weak := face.Candidate{Face: face.Face{Score: 0.55, Box: face.Box{X: 300, Y: 400, W: 60, H: 70}}}
	if goodCandidate(weak, 960, 960, candidateMinSidePx) {
		t.Fatal("0.55 is below the candidate score floor")
	}
}

// The size floor scales with the frame so a 4K stream is not judged by the same
// pixel count as a 960 px decode.
func TestGoodCandidateScalesWithFrame(t *testing.T) {
	small := face.Candidate{Face: face.Face{Score: 0.90, Box: face.Box{W: 30, H: 34}}}
	if !goodCandidate(small, 960, 960, candidateMinSidePx) {
		t.Fatal("30 px is above 2.8% of a 960 px frame")
	}
	if goodCandidate(small, 3840, 2160, candidateMinSidePx) {
		t.Fatal("30 px is below 2.8% of a 2160 px frame")
	}
}
