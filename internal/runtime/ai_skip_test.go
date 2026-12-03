package runtime

import (
	"testing"

	"kanjia/internal/motion"
)

// bitsOf builds a moved set with the given cells set.
func bitsOf(cells ...int) motion.Bits {
	var b motion.Bits
	for _, i := range cells {
		b.Set(i)
	}
	return b
}

// A still frame only justifies skipping inference when the motion detector is
// actually running. With motion off, moved is always empty and skipping would
// turn the detector off with it.
func TestSkipInferenceNeedsMotionGate(t *testing.T) {
	cases := []struct {
		name string
		in   *aiFrame
		want bool
	}{
		{"still and gated", &aiFrame{moved: motion.Bits{}, gated: true}, true},
		{"moved and gated", &aiFrame{moved: bitsOf(12), gated: true}, false},
		{"still without gate", &aiFrame{moved: motion.Bits{}, gated: false}, false},
		{"moved without gate", &aiFrame{moved: bitsOf(3), gated: false}, false},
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
