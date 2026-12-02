package runtime

import "testing"

// A still frame only justifies skipping inference when the motion detector is
// actually running. With motion off, moved is always zero and skipping would
// turn the detector off with it.
func TestSkipInferenceNeedsMotionGate(t *testing.T) {
	cases := []struct {
		name string
		in   *aiFrame
		want bool
	}{
		{"still and gated", &aiFrame{moved: 0, gated: true}, true},
		{"moved and gated", &aiFrame{moved: 1 << 12, gated: true}, false},
		{"still without gate", &aiFrame{moved: 0, gated: false}, false},
		{"moved without gate", &aiFrame{moved: 1 << 3, gated: false}, false},
		{"nil frame", nil, false},
	}
	for _, c := range cases {
		if got := skipInference(c.in); got != c.want {
			t.Fatalf("%s: skipInference = %v, want %v", c.name, got, c.want)
		}
	}
}

// The counter exists so "no events" can be told apart from "no inference".
func TestSkippedStillCounterIsPerLens(t *testing.T) {
	a := &lensAI{lens: "cam#1"}
	a.skippedStill.Add(3)
	b := &lensAI{lens: "cam#2"}
	if got := a.skippedStill.Load(); got != 3 {
		t.Fatalf("skippedStill = %d, want 3", got)
	}
	if got := b.skippedStill.Load(); got != 0 {
		t.Fatalf("other lens skippedStill = %d, want 0", got)
	}
}
