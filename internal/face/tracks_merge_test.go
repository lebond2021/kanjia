package face

import (
	"math"
	"testing"
)

func unit(v ...float32) []float32 {
	var n float64
	for _, x := range v {
		n += float64(x) * float64(x)
	}
	n = math.Sqrt(n)
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = float32(float64(x) / n)
	}
	return out
}

func TestTrackMergesTheSameFaceAfterItMoves(t *testing.T) {
	// Same person, walked from x=10 to x=140: the boxes no longer overlap, but
	// the embeddings do.
	a := []Candidate{{Face: Face{Box: Box{X: 10, Y: 10, W: 80, H: 80}, Score: 0.8}, Vec: unit(1, 0, 0)}}
	b := []Candidate{{Face: Face{Box: Box{X: 140, Y: 10, W: 80, H: 80}, Score: 0.7}, Vec: unit(0.98, 0.05, 0)}}
	got := TrackCandidates([][]Candidate{a, b}, 0.3)
	if len(got) != 1 {
		t.Fatalf("moved face should merge, got %d tracks", len(got))
	}
	if got[0].Face.Score != 0.8 {
		t.Fatalf("merged track should keep the best score, got %v", got[0].Face.Score)
	}
	if got[0].Face.Box.W < 200 {
		t.Fatalf("merged box should cover both positions, got %v", got[0].Face.Box)
	}
}

func TestTrackKeepsTwoPeopleWhoLookAlikeApart(t *testing.T) {
	// Two faces far apart with only mildly similar embeddings stay separate:
	// the box distance is what stops a family from collapsing into one person.
	a := []Candidate{{Face: Face{Box: Box{X: 10, Y: 10, W: 80, H: 80}, Score: 0.8}, Vec: unit(1, 0, 0)}}
	b := []Candidate{{Face: Face{Box: Box{X: 1200, Y: 10, W: 80, H: 80}, Score: 0.8}, Vec: unit(0.9, 0.4, 0)}}
	got := TrackCandidates([][]Candidate{a, b}, 0.3)
	if len(got) != 2 {
		t.Fatalf("distant faces must stay apart, got %d", len(got))
	}
}
