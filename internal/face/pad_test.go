package face

import "testing"

func TestPadRGBGrowsTheCanvasAndRepeatsEdges(t *testing.T) {
	// 2×2: red, green / blue, white.
	src := []byte{
		255, 0, 0, 0, 255, 0,
		0, 0, 255, 255, 255, 255,
	}
	out, w, h := PadRGB(src, 2, 2, 1)
	if w != 6 || h != 6 {
		t.Fatalf("padded size = %dx%d, want 6x6", w, h)
	}
	at := func(x, y int) (byte, byte, byte) {
		i := (y*w + x) * 3
		return out[i], out[i+1], out[i+2]
	}
	if r, g, b := at(2, 2); r != 255 || g != 0 || b != 0 {
		t.Fatalf("top-left source pixel moved: %d,%d,%d", r, g, b)
	}
	if r, g, b := at(0, 0); r != 255 || g != 0 || b != 0 {
		t.Fatalf("edge was not repeated: %d,%d,%d", r, g, b)
	}
	if r, g, b := at(5, 5); r != 255 || g != 255 || b != 255 {
		t.Fatalf("bottom-right edge was not repeated: %d,%d,%d", r, g, b)
	}
}

func TestPadRGBIgnoresNonPositiveFraction(t *testing.T) {
	src := make([]byte, 2*2*3)
	out, w, h := PadRGB(src, 2, 2, 0)
	if w != 2 || h != 2 || &out[0] != &src[0] {
		t.Fatalf("expected the original buffer back, got %dx%d", w, h)
	}
}
