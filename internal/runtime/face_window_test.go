package runtime

import (
	"testing"
	"time"
)

func TestWindowTimesSplitsTheEvent(t *testing.T) {
	start := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	end := start.Add(10 * time.Second)

	got := windowTimes(start, end, 3)
	if len(got) != 3 {
		t.Fatalf("got %d samples, want 3", len(got))
	}
	// Midpoints of the three thirds: 10/6, 5, 50/6 seconds.
	for i, want := range []time.Duration{10 * time.Second / 6, 5 * time.Second, 50 * time.Second / 6} {
		if d := got[i].Sub(start); d != want {
			t.Fatalf("sample %d at +%s, want +%s", i, d, want)
		}
	}
}

func TestWindowTimesOneSampleIsTheMiddle(t *testing.T) {
	start := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	got := windowTimes(start, start.Add(4*time.Second), 1)
	if len(got) != 1 || got[0].Sub(start) != 2*time.Second {
		t.Fatalf("single sample = %v, want +2s", got)
	}
}

func TestWindowTimesClampsShortAndLongEvents(t *testing.T) {
	start := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	// A 100 ms event still gets a 900 ms window, so the second sample is not
	// the same instant as the first.
	short := windowTimes(start, start.Add(100*time.Millisecond), 2)
	if d := short[1].Sub(start); d < 600*time.Millisecond {
		t.Fatalf("short event last sample at +%s, want at least +600ms", d)
	}
	// A five minute event is clipped to 12 s.
	long := windowTimes(start, start.Add(5*time.Minute), 2)
	if d := long[1].Sub(start); d > 12*time.Second {
		t.Fatalf("long event last sample at +%s, want at most +12s", d)
	}
}
