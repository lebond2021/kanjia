package runtime

import (
	"math"
	"testing"

	"kanjia/internal/face"
)

// The centroid is the average of one person's samples, re-normalised. Two
// samples pointing the same way must land on that direction, and a person with
// no samples must not produce a zero vector that matches everything.
func TestCentroidForAveragesOnePerson(t *testing.T) {
	known := []face.Known{
		{PersonID: 7, Vec: []float32{1, 0, 0}},
		{PersonID: 7, Vec: []float32{0, 1, 0}},
		{PersonID: 9, Vec: []float32{-1, 0, 0}},
	}
	c := centroidFor(known, 7)
	if c == nil {
		t.Fatal("two samples must produce a centroid")
	}
	want := 1 / math.Sqrt2
	if math.Abs(float64(c[0])-want) > 1e-6 || math.Abs(float64(c[1])-want) > 1e-6 || math.Abs(float64(c[2])) > 1e-6 {
		t.Fatalf("unexpected centroid: %v", c)
	}
	if n := math.Sqrt(float64(c[0]*c[0] + c[1]*c[1] + c[2]*c[2])); math.Abs(n-1) > 1e-6 {
		t.Fatalf("centroid must be a unit vector, got norm %.6f", n)
	}
	if centroidFor(known, 42) != nil {
		t.Fatal("a person with no samples has no centroid")
	}
	if centroidFor(nil, 7) != nil {
		t.Fatal("an empty library has no centroid")
	}
}

// Samples from another model have a different length; averaging them would
// produce nonsense, so they are skipped instead.
func TestCentroidForSkipsMismatchedVectors(t *testing.T) {
	known := []face.Known{
		{PersonID: 7, Vec: []float32{0, 0, 1}},
		{PersonID: 7, Vec: []float32{1, 0}}, // older, 2-d
	}
	c := centroidFor(known, 7)
	if c == nil || len(c) != 3 {
		t.Fatalf("expected the 3-d vector to define the centroid, got %v", c)
	}
	if c[2] < 0.99 {
		t.Fatalf("the 2-d sample must not be averaged in: %v", c)
	}
}
