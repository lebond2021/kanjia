package runtime

import "testing"

// TestScanBoundsClamps keeps the backfill from becoming an unbounded crawl: the
// handler accepts whatever the caller sends, and one ffmpeg seek per event is
// not cheap.
func TestScanBoundsClamps(t *testing.T) {
	cases := []struct {
		inH, inL    int
		wantH       int
		wantL       int
		description string
	}{
		{0, 0, 24, 40, "defaults"},
		{-5, -5, 24, 40, "negatives fall back to defaults"},
		{6, 12, 6, 12, "explicit values pass through"},
		{24 * 30, 5000, 24 * 14, 200, "upper bounds"},
	}
	for _, c := range cases {
		h, l := scanBounds(c.inH, c.inL)
		if h != c.wantH || l != c.wantL {
			t.Fatalf("%s: scanBounds(%d,%d) = (%d,%d), want (%d,%d)",
				c.description, c.inH, c.inL, h, l, c.wantH, c.wantL)
		}
	}
}
