package runtime

import (
	"strings"
	"testing"

	"kanjia/internal/media"
)

// The master playlist advertises these rungs, so the encoder budget has to
// follow them; a rung that promises 900k and spends 2000k is worse than no
// ladder at all.
func TestHLSVariantForPicksTheRungAtOrBelow(t *testing.T) {
	cases := map[int]int{
		240:  480,
		480:  480,
		540:  480,
		720:  720,
		900:  720,
		1080: 1080,
		1440: 1080,
	}
	for height, want := range cases {
		if got := HLSVariantFor(height).Height; got != want {
			t.Errorf("HLSVariantFor(%d) = %d, want %d", height, got, want)
		}
	}
}

func TestHLSArgsUsesTheRungBitrate(t *testing.T) {
	cases := []struct {
		height int
		want   []string
	}{
		{480, []string{"-b:v 900k", "-maxrate 1125k", "-bufsize 1800k"}},
		{720, []string{"-b:v 2000k", "-maxrate 2500k", "-bufsize 4000k"}},
		{1080, []string{"-b:v 4000k", "-maxrate 5000k", "-bufsize 8000k"}},
	}
	for _, c := range cases {
		args := hlsArgs(HLSProfile{Codec: "h264", Height: c.height}, media.CodecH264, "/tmp/hls", 2, 6, false)
		joined := strings.Join(args, " ")
		for _, want := range c.want {
			if !strings.Contains(joined, want) {
				t.Errorf("height %d: missing %q in\n%s", c.height, want, joined)
			}
		}
	}
}

// A hand-written height between rungs still has to produce a sane command.
func TestHLSArgsHandlesOddHeights(t *testing.T) {
	args := hlsArgs(HLSProfile{Codec: "h264", Height: 540}, media.CodecH264, "/tmp/hls", 2, 6, false)
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "scale=-2:540") {
		t.Errorf("scale should follow the requested height:\n%s", joined)
	}
	if !strings.Contains(joined, "-b:v 900k") {
		t.Errorf("540 should borrow the 480 budget:\n%s", joined)
	}
}
