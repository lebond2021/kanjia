package misssource

import (
	"testing"
	"time"
)

// The old rule forgave a session for one frame of any kind, or for ten seconds
// of nothing at all. Both are how a broken camera looked healthy: it connected,
// delivered a keyframe and died, so the backoff went back to 1 s forever; or it
// carried audio only, which is a frozen picture in a living connection. These
// tests pin the evidence a session now has to carry, and that the per-incident
// count keeps growing across those resets.

func TestStableSessionNeedsVideoFrames(t *testing.T) {
	// audio-only is expressed as video=0: audio frames never reach this
	// decision, which is the point of counting them separately.
	cases := []struct {
		name  string
		video int64
		lived time.Duration
		want  bool
	}{
		{"single video frame", 1, 50 * time.Millisecond, false},
		{"audio only for 30 s", 0, 30 * time.Second, false},
		{"thirty video frames over 2 s", 30, 2 * time.Second, true},
		{"ten seconds with no frames", 0, 10 * time.Second, false},
	}
	for _, c := range cases {
		if got := stableSession(c.video, c.lived); got != c.want {
			t.Errorf("%s: stableSession(%d video frames, %s) = %v, want %v",
				c.name, c.video, c.lived, got, c.want)
		}
	}
}

// A camera that reconnects, delivers a frame and dies again keeps resetting the
// backoff, which is why the attempt counter alone cannot show the problem. The
// incident counter is the lifetime count for the lens and must survive a reset.
func TestIncidentAttemptsSurviveBackoffResets(t *testing.T) {
	var r reconnect
	for i := 1; i <= 4; i++ {
		r.next(0, time.Second)
		if r.attempt != i || r.incident != i {
			t.Fatalf("after %d failed dials: attempt=%d incident=%d, want %d/%d",
				i, r.attempt, r.incident, i, i)
		}
	}
	if r.backoff != 16*time.Second {
		t.Fatalf("backoff after four failures = %s, want 16s", r.backoff)
	}

	// A session that carried real video is allowed to forgive the backoff.
	r.next(120, 5*time.Second)
	if r.backoff != 2*time.Second {
		t.Errorf("backoff after a stable session = %s, want 2s (one second base)", r.backoff)
	}
	if r.attempt != 0 {
		t.Errorf("attempt after a stable session = %d, want 0", r.attempt)
	}
	if r.incident != 5 {
		t.Errorf("incident after a stable session = %d, want 5: a reset must not clear it", r.incident)
	}

	// One frame over ten seconds is exactly what the old rule counted as
	// stable. It must not reset anything now.
	r.next(1, 10*time.Second)
	if r.attempt != 1 || r.incident != 6 {
		t.Errorf("after one frame: attempt=%d incident=%d, want 1/6", r.attempt, r.incident)
	}
	if r.backoff != 4*time.Second {
		t.Errorf("backoff after one frame = %s, want 4s: it must keep growing", r.backoff)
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
