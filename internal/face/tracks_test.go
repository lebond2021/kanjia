package face

import (
	"math"
	"testing"
)

func cand(x, y, w, h, score float64, vec ...float32) Candidate {
	return Candidate{
		Face: Face{Box: Box{X: x, Y: y, W: w, H: h}, Score: score},
		Vec:  vec,
	}
}

func TestTrackAveragesTwoFrames(t *testing.T) {
	a := []Candidate{cand(10, 10, 100, 100, 0.8, 1, 0)}
	b := []Candidate{cand(12, 12, 100, 100, 0.6, 0, 1)}
	got := TrackCandidates([][]Candidate{a, b}, 0.3)
	if len(got) != 1 {
		t.Fatalf("want one track, got %d", len(got))
	}
	// Weighted by score (0.8 vs 0.6) then scaled to unit length: the ratio of
	// the two components must survive.
	if got[0].Vec[0] <= got[0].Vec[1] {
		t.Fatalf("weighting lost: %v", got[0].Vec)
	}
	if n := math.Hypot(float64(got[0].Vec[0]), float64(got[0].Vec[1])); math.Abs(n-1) > 1e-4 {
		t.Fatalf("vector not unit length: %v", n)
	}
	if math.Abs(got[0].Face.Box.X-11) > 1e-6 {
		t.Fatalf("box not averaged: %v", got[0].Face.Box.X)
	}
	if got[0].Face.Score != 0.8 {
		t.Fatalf("score should keep the best: %v", got[0].Face.Score)
	}
}

func TestTrackKeepsFacesApart(t *testing.T) {
	a := []Candidate{cand(0, 0, 100, 100, 0.9, 1, 0), cand(400, 0, 100, 100, 0.9, 0, 1)}
	b := []Candidate{cand(2, 2, 100, 100, 0.9, 1, 0), cand(402, 2, 100, 100, 0.9, 0, 1)}
	got := TrackCandidates([][]Candidate{a, b}, 0.3)
	if len(got) != 2 {
		t.Fatalf("two faces must stay two tracks, got %d", len(got))
	}
}

func TestTrackSingleFrameIsUnchanged(t *testing.T) {
	in := []Candidate{cand(5, 5, 60, 60, 0.7, 3, 4)}
	got := TrackCandidates([][]Candidate{in}, 0.3)
	if len(got) != 1 {
		t.Fatalf("want one, got %d", len(got))
	}
	if got[0].Vec[0] != 3 || got[0].Vec[1] != 4 {
		t.Fatalf("single frame must not rescale the vector: %v", got[0].Vec)
	}
}

func TestTrackIgnoresEmptyFrames(t *testing.T) {
	got := TrackCandidates([][]Candidate{{}, {}, {cand(1, 1, 50, 50, 0.5, 1)}}, 0.3)
	if len(got) != 1 {
		t.Fatalf("want one, got %d", len(got))
	}
}
