package runtime

import (
	"testing"

	"kanjia/internal/face"
)

func backfillCand(score, side float64) face.Candidate {
	return face.Candidate{
		Face: face.Face{Box: face.Box{X: 100, Y: 100, W: side, H: side}, Score: score},
	}
}

func TestBackfillKeepsAFaceThePersonGateDropped(t *testing.T) {
	g := faceGates{minRecog: 64}
	c := backfillCand(0.86, 67)
	if !backfillKeepsFace(c, "no_person", g) {
		t.Fatal("a big, confident face must survive the rescan even without a person box")
	}
}

func TestBackfillStillRejectsUnclearFaces(t *testing.T) {
	g := faceGates{minRecog: 64}
	if backfillKeepsFace(backfillCand(0.70, 90), "no_person", g) {
		t.Fatal("a weak detection is not worth a candidate slot")
	}
	if backfillKeepsFace(backfillCand(0.95, 40), "no_person", g) {
		t.Fatal("a face below recog_min_px cannot be recognised later either")
	}
}

func TestBackfillOnlyRelaxesThePersonGate(t *testing.T) {
	g := faceGates{minRecog: 64}
	for _, why := range []string{"too_small", "too_dark", "low_quality", "low_score", "side_face"} {
		if backfillKeepsFace(backfillCand(0.99, 200), why, g) {
			t.Fatalf("%s must stay a rejection", why)
		}
	}
}

func TestBackfillKeepsEverythingWhenTheSizeGateIsOff(t *testing.T) {
	if !backfillKeepsFace(backfillCand(0.81, 12), "no_person", faceGates{minRecog: 0}) {
		t.Fatal("with recog_min_px=0 the size part of the check is disabled")
	}
}
