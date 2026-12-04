package runtime

import (
	"strings"
	"testing"
)

// The hint is what turns a wall of numbers into an action. Each branch must
// name the next step, not restate the counts.
func TestCalibrationHint(t *testing.T) {
	cases := []struct {
		name string
		c    Calibration
		want string
	}{
		{"empty library", Calibration{Candidates: 3}, "还没有人脸向量"},
		{"no candidates", Calibration{Vectors: 2, Candidates: 0}, "还没有候选脸"},
		{"only suspects", Calibration{Vectors: 2, Candidates: 4, Suspect: 3, Threshold: 0.42}, "领先幅度调小"},
		{"nothing reaches the bar", Calibration{Vectors: 2, Candidates: 4, Unknown: 4, BestScore: 0.31, Threshold: 0.42}, "还没够到阈值"},
		{"too strict", Calibration{Vectors: 2, Candidates: 40, Unknown: 30, Named: 4, Threshold: 0.42}, "偏保守"},
	}
	for _, c := range cases {
		got := calibrationHint(c.c)
		if !strings.Contains(got, c.want) {
			t.Fatalf("%s: hint %q does not mention %q", c.name, got, c.want)
		}
	}
}
