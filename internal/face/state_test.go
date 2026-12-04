package face

import "testing"

// The three states are the whole point of keeping Match.Second around: a face
// that clears the threshold but cannot be told apart from a second person is
// "suspect", not "unknown".
func TestMatchState(t *testing.T) {
	const threshold, margin = 0.42, 0.06
	cases := []struct {
		name  string
		m     Match
		state string
	}{
		{"clear win", Match{Name: "爸", Score: 0.61, Second: 0.20}, StateNamed},
		{"below threshold", Match{Name: "爸", Score: 0.35, Second: 0.10}, StateUnknown},
		{"two people too close", Match{Name: "爸", Score: 0.55, Second: 0.53}, StateSuspect},
		{"no second person", Match{Name: "爸", Score: 0.50, Second: -1}, StateNamed},
		{"empty match", Match{Score: -1}, StateUnknown},
	}
	for _, c := range cases {
		if got := c.m.State(threshold, margin); got != c.state {
			t.Fatalf("%s: state %q, want %q", c.name, got, c.state)
		}
	}
}
