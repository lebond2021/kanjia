package misssource

import (
	"testing"
	"time"
)

// The reconnect loop used to grow its backoff to 30 s and never bring it back
// down, so one long outage left every later hiccup waiting half a minute for a
// retry. These tests pin what counts as a working session and how far the
// jitter may move a retry.

func TestStableSessionResetsTheBackoff(t *testing.T) {
	cases := []struct {
		name   string
		frames int64
		lived  time.Duration
		want   bool
	}{
		{"delivered media", 1, 50 * time.Millisecond, true},
		{"stayed up, no media", 0, 11 * time.Second, true},
		{"failed fast", 0, 2 * time.Second, false},
		{"dial timeout", 0, 0, false},
	}
	for _, c := range cases {
		if got := stableSession(c.frames, c.lived); got != c.want {
			t.Errorf("%s: stableSession(%d, %s) = %v, want %v", c.name, c.frames, c.lived, got, c.want)
		}
	}
}

func TestJitterStaysInsideTwentyPercent(t *testing.T) {
	for _, d := range []time.Duration{time.Second, 4 * time.Second, 30 * time.Second} {
		span := d / 5
		for i := 0; i < 200; i++ {
			got := jitterWait(d)
			if got < d-span || got > d+span {
				t.Fatalf("jitterWait(%s) = %s, outside +-%s", d, got, span)
			}
		}
	}
	if got := jitterWait(0); got != 0 {
		t.Fatalf("jitterWait(0) = %s, want 0", got)
	}
}
