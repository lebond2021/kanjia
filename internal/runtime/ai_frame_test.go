package runtime

import (
	"math"
	"testing"

	"kanjia/internal/ai"
)

// makeFrame builds a w×h RGB frame with uniform grey content and black bars of
// the given height at the top and bottom (the decoder's letterbox).
func makeFrame(w, h, barTop, barBottom int, content byte) []byte {
	buf := make([]byte, w*h*3)
	for y := 0; y < h; y++ {
		v := content
		if y < barTop || y >= h-barBottom {
			v = 0
		}
		for x := 0; x < w; x++ {
			i := (y*w + x) * 3
			buf[i], buf[i+1], buf[i+2] = v, v, v
		}
	}
	return buf
}

// TestAISquareDropsLetterboxBars is the regression for object detection going
// quiet once the decoder switched to 960×960 frames: the old code handed the
// 640×640 model the top-left corner of a 960×960 buffer, which is mostly black
// letterbox. The square fed to the model must be all content, and the top-left
// pixel must come from inside the picture.
func TestAISquareDropsLetterboxBars(t *testing.T) {
	const w, h, bar = 960, 960, 210
	frame := makeFrame(w, h, bar, bar, 200)

	sq, tf, err := aiSquare(frame, w, h)
	if err != nil {
		t.Fatalf("aiSquare: %v", err)
	}
	if len(sq) != aiInputSize*aiInputSize*3 {
		t.Fatalf("square = %d bytes, want %d", len(sq), aiInputSize*aiInputSize*3)
	}
	if tf.y0 < bar-2 || tf.y0 > bar+2 {
		t.Fatalf("content y0 = %d, want ~%d", tf.y0, bar)
	}
	// The fitted content is 640 wide and 540·(640/960)=360 tall, centred: the
	// top 140 rows are padding and must be the grey fill, not black bars.
	padTop := tf.padY
	px := func(x, y int) byte { return sq[(y*aiInputSize+x)*3] }
	if got := px(320, 5); got != 114 {
		t.Fatalf("top padding pixel = %d, want 114 (grey fill)", got)
	}
	if got := px(320, padTop+5); got != 200 {
		t.Fatalf("first content pixel = %d, want 200 (real picture, not letterbox)", got)
	}
	if tf.scale <= 0.66 || tf.scale >= 0.67 {
		t.Fatalf("scale = %v, want ~0.6667", tf.scale)
	}
}

// TestAISquareMapsBoxesBackToFrame proves a box in model space lands where the
// object actually is on the full frame — the coordinate contract every caller
// (event thumbnails, face person regions, zone masks) relies on.
func TestAISquareMapsBoxesBackToFrame(t *testing.T) {
	const w, h, bar = 960, 960, 210
	frame := makeFrame(w, h, bar, bar, 200)
	_, tf, err := aiSquare(frame, w, h)
	if err != nil {
		t.Fatalf("aiSquare: %v", err)
	}

	// A square model box in the middle of the fitted content. The content is
	// 960×540 scaled to 640×360, so a 128 px box in model space is 192 px on the
	// frame: 192/960 = 0.2 either way, centred at 0.5.
	side := 0.2
	in := ai.Box{X: 0.5 - side/2, Y: 0.5 - side/2, W: side, H: side}
	out := tf.mapBox(in, w, h)
	if math.Abs(out.X-0.4) > 0.02 || math.Abs(out.W-0.2) > 0.02 {
		t.Fatalf("mapped X/W = %v/%v, want ~0.4/0.2", out.X, out.W)
	}
	if math.Abs(out.Y-0.4) > 0.02 || math.Abs(out.H-0.2) > 0.02 {
		t.Fatalf("mapped Y/H = %v/%v, want ~0.4/0.2", out.Y, out.H)
	}

	// A box that sits in the padding has no frame counterpart and must clamp
	// instead of going negative.
	pad := tf.mapBox(ai.Box{X: 0, Y: 0, W: 0.05, H: 0.05}, w, h)
	if pad.X < 0 || pad.Y < 0 || pad.W < 0 || pad.H < 0 {
		t.Fatalf("padding box mapped negative: %+v", pad)
	}
}
