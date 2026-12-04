package thumb

import (
	"image"
	"image/color"
	"testing"
)

// checker builds an 8x8 board of 2x2 black and white squares.
func checker() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			c := color.RGBA{A: 255}
			if (x/2+y/2)%2 == 1 {
				c = color.RGBA{R: 255, G: 255, B: 255, A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func TestDownscaleAveragesTheSourceBlock(t *testing.T) {
	// Every 4x4 block of the checker holds two black and two white columns or
	// rows, so a 4x downscale must land on 127 or 128 everywhere: a box filter
	// averages, it does not sample.
	got := Downscale(checker(), 2)
	if got == nil {
		t.Fatal("Downscale returned nil for a real downscale")
	}
	if w, h := got.Bounds().Dx(), got.Bounds().Dy(); w != 2 || h != 2 {
		t.Fatalf("size = %dx%d, want 2x2", w, h)
	}
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			r, _, _, a := got.At(x, y).RGBA()
			if r>>8 < 120 || r>>8 > 135 {
				t.Fatalf("pixel %d,%d = %d, want near 128", x, y, r>>8)
			}
			if a>>8 != 255 {
				t.Fatalf("pixel %d,%d lost its alpha: %d", x, y, a>>8)
			}
		}
	}
}

func TestDownscaleKeepsTheAspectRatio(t *testing.T) {
	wide := image.NewRGBA(image.Rect(0, 0, 960, 540))
	got := Downscale(wide, 480)
	if got == nil {
		t.Fatal("nil for 960x540 -> 480")
	}
	if w, h := got.Bounds().Dx(), got.Bounds().Dy(); w != 480 || h != 270 {
		t.Fatalf("size = %dx%d, want 480x270", w, h)
	}
}

func TestDownscaleRefusesWhenAlreadySmallEnough(t *testing.T) {
	img := checker()
	if got := Downscale(img, 8); got != nil {
		t.Fatalf("width == source width should return nil, got %v", got.Bounds())
	}
	if got := Downscale(img, 16); got != nil {
		t.Fatalf("upscaling should return nil, got %v", got.Bounds())
	}
	if got := Downscale(img, 0); got != nil {
		t.Fatalf("width 0 should return nil, got %v", got.Bounds())
	}
	if got := Downscale(nil, 4); got != nil {
		t.Fatalf("nil source should return nil, got %v", got.Bounds())
	}
}

func TestDownscaleRoundsTinyHeightsUp(t *testing.T) {
	// 960x4 down to 480 rounds to 2, and 960x2 to 480 rounds to 1; a zero
	// height would make image.RGBA panic.
	got := Downscale(image.NewRGBA(image.Rect(0, 0, 960, 2)), 480)
	if got == nil || got.Bounds().Dy() != 1 {
		t.Fatalf("got %v, want height 1", got)
	}
}
