package face

import (
	"math"
	"testing"
)

func vec(v ...float32) []float32 { return v }

// noisy builds a vector close to base with a small orthogonal wobble.
func noisy(base []float32, wobble float32) []float32 {
	out := make([]float32, len(base))
	copy(out, base)
	out[1] = wobble
	return out
}

func TestBestAveragesSamplesPerPerson(t *testing.T) {
	// Three samples of one person, each individually mediocre (0.30, 0.34,
	// 0.36) but all leaning the same way: their centroid clears the threshold,
	// which is the whole point of keeping several enrolments.
	base := []float32{1, 0, 0}
	lib := []Embedding{
		{PersonID: 1, Name: "张三", Vec: noisy(base, 0.55)},
		{PersonID: 1, Name: "张三", Vec: noisy(base, 0.62)},
		{PersonID: 1, Name: "张三", Vec: noisy(base, 0.48)},
	}
	m, ok := Best(vec(1, 0.5, 0), lib, 0.42, 0.06)
	if !ok || m.PersonID != 1 {
		t.Fatalf("centroid should carry the match: %+v ok=%v", m, ok)
	}
	if m.Second != -1 {
		t.Fatalf("a single person has no runner-up, got %v", m.Second)
	}
}

func TestBestKeepsTheRunnerUpDistinct(t *testing.T) {
	// Two samples of person 1 and one of person 2. The runner-up must be
	// person 2, not the second sample of person 1: a person cannot be their
	// own competition, and the margin exists to separate people.
	lib := []Embedding{
		{PersonID: 1, Name: "张三", Vec: vec(1, 0, 0)},
		{PersonID: 1, Name: "张三", Vec: vec(0.99, 0.05, 0)},
		{PersonID: 2, Name: "李四", Vec: vec(0.9, 0.4, 0)},
	}
	m, ok := Best(vec(1, 0.02, 0), lib, 0.42, 0.06)
	if !ok || m.PersonID != 1 {
		t.Fatalf("want 张三: %+v ok=%v", m, ok)
	}
	want := Cosine(vec(1, 0.02, 0), vec(0.9, 0.4, 0))
	if math.Abs(m.Second-want) > 1e-6 {
		t.Fatalf("runner-up should be 李四 at %.4f, got %.4f", want, m.Second)
	}
}

func TestBestSuspectWhenTwoPeopleAreClose(t *testing.T) {
	lib := []Embedding{
		{PersonID: 1, Name: "张三", Vec: vec(1, 0, 0)},
		{PersonID: 2, Name: "李四", Vec: vec(0.98, 0.2, 0)},
	}
	m, ok := Best(vec(1, 0, 0), lib, 0.42, 0.1)
	if ok {
		t.Fatalf("two close people must not produce a name: %+v", m)
	}
	if m.State(0.42, 0.1) != StateSuspect {
		t.Fatalf("want suspect, got %s", m.State(0.42, 0.1))
	}
}

func TestBestIgnoresVectorsOfAnotherModel(t *testing.T) {
	lib := []Embedding{
		{PersonID: 1, Name: "旧模型", Vec: vec(1, 0)},
		{PersonID: 2, Name: "新模型", Vec: vec(0.2, 1, 0)},
	}
	m, _ := Best(vec(1, 0, 0), lib, 0.42, 0.06)
	if m.PersonID != 2 {
		t.Fatalf("a 2-d vector must not be compared against a 3-d probe: %+v", m)
	}
}
