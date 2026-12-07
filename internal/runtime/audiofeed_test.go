package runtime

import "testing"

// The camera sends 20 ms Opus packets, but it also drops some of them. The
// Ogg granule has to follow the wall clock, or ffmpeg thinks the audio track
// runs slower than the video and the HLS muxer waits for it forever.
func TestOpusSamplesFollowsArrivalTime(t *testing.T) {
	cases := []struct {
		name    string
		lastPTS int64
		pts     int64
		want    int
	}{
		{"first packet", 0, 1_000_000, 960},
		{"backwards", 2_000_000, 1_000_000, 960},
		{"same stamp", 2_000_000, 2_000_000, 960},
		{"one frame", 1_000_000, 1_020_000, 960},
		{"one dropped", 1_000_000, 1_040_000, 1920},
		{"tiny gap clamps up", 1_000_000, 1_001_000, 120},
		{"long pause clamps down", 1_000_000, 5_000_000, 4800},
	}
	for _, c := range cases {
		if got := opusSamples(c.lastPTS, c.pts); got != c.want {
			t.Errorf("%s: opusSamples(%d, %d) = %d, want %d",
				c.name, c.lastPTS, c.pts, got, c.want)
		}
	}
}
