package thumb

import (
	"image"
	"image/color"
	"testing"
)

// letterboxed builds a square image with a bright band in the middle.
func letterboxed(size, top, bottom int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := top; y < size-bottom; y++ {
		for x := 0; x < size; x++ {
			img.Set(x, y, color.RGBA{R: uint8(80 + x%60), G: 120, B: 60, A: 255})
		}
	}
	return img
}

func TestTrimRemovesTheBars(t *testing.T) {
	src := letterboxed(240, 52, 52)
	got := Trim(src)
	b := got.Bounds()
	if b.Dx() != 240 || b.Dy() != 136 {
		t.Fatalf("trimmed to %dx%d, want 240x136", b.Dx(), b.Dy())
	}
}

func TestTrimLeavesAFullFrameAlone(t *testing.T) {
	src := letterboxed(120, 0, 0)
	got := Trim(src)
	if b := got.Bounds(); b.Dx() != 120 || b.Dy() != 120 {
		t.Fatalf("trimmed to %dx%d, want untouched", b.Dx(), b.Dy())
	}
}

func TestTrimKeepsADarkScene(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 160, 160))
	for y := 0; y < 160; y++ {
		for x := 0; x < 160; x++ {
			v := uint8(10 + (x+y)%14) // dark, but textured
			img.Set(x, y, color.RGBA{R: v, G: v, B: v, A: 255})
		}
	}
	got := Trim(img)
	if b := got.Bounds(); b.Dx() != 160 || b.Dy() != 160 {
		t.Fatalf("trimmed a dark scene to %dx%d", b.Dx(), b.Dy())
	}
}

func TestTrimRefusesToEatMostOfThePicture(t *testing.T) {
	// Bars on both ends that would leave less than half the height.
	src := letterboxed(200, 70, 70)
	got := Trim(src)
	if b := got.Bounds(); b.Dx() != 200 || b.Dy() != 200 {
		t.Fatalf("trimmed to %dx%d, want untouched", b.Dx(), b.Dy())
	}
}
