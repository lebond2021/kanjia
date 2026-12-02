package runtime

import (
	"testing"
	"time"
)

// TestShouldMergeAI pins the two rules that made "person/pet events" look far
// rarer than they were: a burst used to extend whatever row was open, so a cat
// walking past a person became part of the person event, and a room that stayed
// occupied all evening produced a single row spanning hours.
func TestShouldMergeAI(t *testing.T) {
	const gap = 20_000
	now := int64(1_800_000_000_000)

	cases := []struct {
		name       string
		lastFire   int64
		eventStart int64
		open, kind string
		want       bool
	}{
		{"same kind, recent, fresh row", now - 5_000, now - 10_000, "person", "person", true},
		{"different kind", now - 5_000, now - 10_000, "person", "pet", false},
		{"no open row", now - 5_000, 0, "", "person", false},
		{"gap expired", now - 30_000, now - 40_000, "person", "person", false},
		{"open row too old", now - 5_000, now - aiEventMaxSpan.Milliseconds() - 1, "person", "person", false},
		{"open row at the limit", now - 5_000, now - aiEventMaxSpan.Milliseconds() + 1, "person", "person", true},
	}
	for _, c := range cases {
		got := shouldMergeAI(now, c.lastFire, c.eventStart, c.open, c.kind, gap)
		if got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	if aiEventMaxSpan < 30*time.Second {
		t.Fatalf("merge window %v is too short to be useful", aiEventMaxSpan)
	}
}
