package httpapi

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"kanjia/internal/store"
)

// getRaw fetches a URL as bytes: the harness helper decodes JSON, and a JPEG
// is not JSON.
func (h *harness) getRaw(t *testing.T, path, token string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, h.srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := h.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, body
}

// seedThumb writes a 960x960 JPEG and returns an event pointing at it.
func seedThumb(t *testing.T, h *harness) int64 {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 960, 960))
	for y := 0; y < 960; y++ {
		for x := 0; x < 960; x++ {
			// A gradient plus a hard edge: something a box filter can average.
			v := uint8((x*255/959 + y*255/959) / 2)
			if x > 480 {
				v = 255 - v
			}
			img.SetRGBA(x, y, color.RGBA{R: v, G: uint8(255 - v), B: 90, A: 255})
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "cover.jpg")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 90}); err != nil {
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

func TestEventThumbScalesDown(t *testing.T) {
	h := newHarness(t)
	seedLens(t, h)
	token := h.login(t)
	id := seedThumb(t, h)

	code, full := h.getRaw(t, fmt.Sprintf("/api/events/%d/thumb", id), token)
	if code != http.StatusOK {
		t.Fatalf("full thumb: status=%d", code)
	}
	code, small := h.getRaw(t, fmt.Sprintf("/api/events/%d/thumb?w=480", id), token)
	if code != http.StatusOK {
		t.Fatalf("scaled thumb: status=%d", code)
	}
	if len(small) >= len(full) {
		t.Fatalf("w=480 sent %d bytes, original %d: no saving happened", len(small), len(full))
	}
	img, err := jpeg.Decode(bytes.NewReader(small))
	if err != nil {
		t.Fatalf("scaled thumb is not a JPEG: %v", err)
	}
	if w, hgt := img.Bounds().Dx(), img.Bounds().Dy(); w != 480 || hgt != 480 {
		t.Fatalf("scaled to %dx%d, want 480x480", w, hgt)
	}

	// A width we do not honour must fall back to the stored file, not to an
	// error: bookmarks and hand-typed numbers are allowed to be silly.
	for _, q := range []string{"?w=5", "?w=4000", "?w=abc", "?w="} {
		code, body := h.getRaw(t, fmt.Sprintf("/api/events/%d/thumb%s", id, q), token)
		if code != http.StatusOK {
			t.Fatalf("%s: status=%d", q, code)
		}
		if !bytes.Equal(body, full) {
			t.Fatalf("%s: expected the original file, got %d bytes vs %d", q, len(body), len(full))
		}
	}
}

func TestEventThumbMissingStillFourOhFour(t *testing.T) {
	h := newHarness(t)
	seedLens(t, h)
	token := h.login(t)
	id, err := h.st.InsertEvent(context.Background(), store.Event{
		LensID: "cam1#1", Type: "motion", StartMS: 1000, EndMS: 2000, Detections: "[]",
	})
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := h.getRaw(t, fmt.Sprintf("/api/events/%d/thumb?w=480", id), token); code != http.StatusNotFound {
		t.Fatalf("no thumbnail should 404, got %d", code)
	}
}
