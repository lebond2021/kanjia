package runtime

import (
	"bytes"
	"image"
	"image/jpeg"
	"testing"

	"kanjia/internal/ai"
	"kanjia/internal/decode"
)

// letterboxFrame builds a square frame the way the decoder hands it over: a
// wide picture with black bars above and below.
func letterboxFrame(w, h, top, bottom int) decode.Frame {
	rgb := make([]byte, w*h*3)
	fill(rgb, w, h, 0, top, w, h-bottom, 180)
	// Give the picture some texture so the JPEG is not a flat block.
	for y := top; y < h-bottom; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 3
			v := byte(120 + (x*7+y*3)%90)
			rgb[i], rgb[i+1], rgb[i+2] = v, v/2, 60
		}
	}
	return decode.Frame{RGB: rgb, W: w, H: h}
}

func decodeJPEG(t *testing.T, raw []byte) image.Image {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode thumbnail: %v", err)
	}
	return img
}

func TestEncodeJPEGDropsThePadding(t *testing.T) {
	f := letterboxFrame(960, 960, 210, 210)
	raw, err := encodeJPEG(f, nil, 80)
	if err != nil {
		t.Fatalf("encodeJPEG: %v", err)
	}
	img := decodeJPEG(t, raw)
	b := img.Bounds()
	if b.Dx() != 960 || b.Dy() != 540 {
		t.Fatalf("thumbnail is %dx%d, want 960x540", b.Dx(), b.Dy())
	}
}

func TestEncodeJPEGKeepsAFrameWithoutPadding(t *testing.T) {
	f := letterboxFrame(320, 180, 0, 0)
	raw, err := encodeJPEG(f, nil, 80)
	if err != nil {
		t.Fatalf("encodeJPEG: %v", err)
	}
	img := decodeJPEG(t, raw)
	if b := img.Bounds(); b.Dx() != 320 || b.Dy() != 180 {
		t.Fatalf("thumbnail is %dx%d, want 320x180", b.Dx(), b.Dy())
	}
}

func TestCropBoxFollowsTheCrop(t *testing.T) {
	// A box covering the whole padded frame must cover the cropped picture.
	whole := cropBox(ai.Box{X: 0, Y: 0, W: 1, H: 1}, 960, 960, 0, 210, 960, 540)
	if whole.X != 0 || whole.Y != 0 || whole.W != 1 || whole.H != 1 {
		t.Fatalf("whole-frame box became %+v", whole)
	}

	// A box in the middle of the picture keeps its size: 540/960 of the height.
	mid := cropBox(ai.Box{X: 0.25, Y: 0.25, W: 0.5, H: 0.5}, 960, 960, 0, 210, 960, 540)
	if mid.X != 0.25 || mid.W != 0.5 {
		t.Fatalf("x/width changed: %+v", mid)
	}
	if mid.Y < 0 || mid.Y+mid.H > 1 {
		t.Fatalf("y/height escaped the crop: %+v", mid)
	}

	// A box that fell entirely inside the top bar has nowhere left to go.
	bar := cropBox(ai.Box{X: 0.2, Y: 0.02, W: 0.4, H: 0.05}, 960, 960, 0, 210, 960, 540)
	if bar.W != 0 || bar.H != 0 {
		t.Fatalf("bar box survived: %+v", bar)
	}
}
