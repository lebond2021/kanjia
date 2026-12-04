package hub

import (
	"testing"
	"time"
)

func TestBackoffGrowsPastTheTable(t *testing.T) {
	o := Options{Backoff: []time.Duration{time.Second, 2 * time.Second}, BackoffCap: 10 * time.Second}
	o.apply()

	cases := []struct {
		attempt int
		want    time.Duration
	}{
		{1, time.Second},
		{2, 2 * time.Second},
		{3, 2 * time.Second * 2},
		{4, 2 * time.Second * 3},
		{5, 2 * time.Second * 4},
		{6, 2 * time.Second * 5},
		{50, 10 * time.Second},
	}
	for _, c := range cases {
		if got := o.backoffFor(c.attempt); got != c.want {
			t.Errorf("attempt %d: got %s, want %s", c.attempt, got, c.want)
		}
	}
}

func TestBackoffDefaultsCapAtTwoMinutes(t *testing.T) {
	o := Options{}
	o.apply()
	if o.BackoffCap != 2*time.Minute {
		t.Fatalf("cap = %s, want 2m", o.BackoffCap)
	}
	if got := o.backoffFor(100); got != 2*time.Minute {
		t.Fatalf("attempt 100 = %s, want the cap", got)
	}
	if got := o.backoffFor(0); got != o.Backoff[0] {
		t.Fatalf("attempt 0 = %s, want the first step", got)
	}
}
