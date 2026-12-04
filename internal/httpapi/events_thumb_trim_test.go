package httpapi

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"kanjia/internal/store"
)

// seedLetterboxedThumb stores the shape older versions wrote: a square canvas
// with the picture in the middle and black bars above and below.
func seedLetterboxedThumb(t *testing.T, h *harness) int64 {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 960, 960))
	for y := 210; y < 750; y++ {
		for x := 0; x < 960; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(60 + x%120), G: 130, B: 70, A: 255})
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "old-cover.jpg")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	f.Close()

	id, err := h.st.InsertEvent(context.Background(), store.Event{
		LensID: "cam1#1", Type: "motion", StartMS: 1000, EndMS: 2000,
		ThumbPath: path, Detections: "[]",
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestEventThumbTrimsOldLetterbox(t *testing.T) {
	h := newHarness(t)
	seedLens(t, h)
	token := h.login(t)
	id := seedLetterboxedThumb(t, h)

	code, body := h.getRaw(t, fmt.Sprintf("/api/events/%d/thumb?w=480", id), token)
	if code != http.StatusOK {
		t.Fatalf("status=%d", code)
	}
	img, err := jpeg.Decode(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	b := img.Bounds()
	if b.Dx() != 480 {
		t.Fatalf("resized to %dx%d, want 480 wide", b.Dx(), b.Dy())
	}
	// JPEG ringing leaves the first bar row a shade brighter than black, so the
	// trim can stop a row or two early: allow that, but not the 480x480 square.
	if b.Dy() < 268 || b.Dy() > 272 {
		t.Fatalf("resized to %dx%d, want about 480x270 (bars trimmed)", b.Dx(), b.Dy())
	}
}
