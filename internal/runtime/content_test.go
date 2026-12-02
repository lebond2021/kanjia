package runtime

import "testing"

func fill(rgb []byte, w, h, x0, y0, x1, y1 int, v byte) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := (y*w + x) * 3
			rgb[i], rgb[i+1], rgb[i+2] = v, v, v
		}
	}
}

func TestContentRectTrimsLetterbox(t *testing.T) {
	const w, h = 96, 96
	rgb := make([]byte, w*h*3)
	fill(rgb, w, h, 0, 0, w, 24, 0)     // top bar
	fill(rgb, w, h, 0, 72, w, h, 0)     // bottom bar
	fill(rgb, w, h, 0, 24, w, 72, 200)  // video area
	x0, y0, cw, ch := contentRect(rgb, w, h)
	if x0 != 0 || cw != w {
		t.Fatalf("x0=%d cw=%d, want 0/%d", x0, cw, w)
	}
	if y0 != 24 || ch != 48 {
		t.Fatalf("y0=%d ch=%d, want 24/48", y0, ch)
	}
}

func TestContentRectKeepsDarkFrame(t *testing.T) {
	const w, h = 64, 64
	rgb := make([]byte, w*h*3)
	// A genuinely dark scene must not be mistaken for bars.
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 3
			v := byte(10 + (x+y)%12)
			rgb[i], rgb[i+1], rgb[i+2] = v, v, v
		}
	}
	x0, y0, cw, ch := contentRect(rgb, w, h)
	if x0 != 0 || y0 != 0 || cw != w || ch != h {
		t.Fatalf("got %d,%d %dx%d, want full frame", x0, y0, cw, ch)
	}
}
