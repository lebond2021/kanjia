package runtime

import (
	"bytes"
	"context"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNormalizeStripFillsAndClamps(t *testing.T) {
	base := StripSpec{Lens: "cam#1", FromMS: 1_000, ToMS: 61_000}

	got, err := NormalizeStrip(base)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Cols != stripDefaultCols {
		t.Fatalf("cols = %d, want the default %d", got.Cols, stripDefaultCols)
	}

	for _, tc := range []struct{ in, want int }{
		{2, stripMinCols},
		{-3, stripDefaultCols},
		{99, stripMaxCols},
		{16, 16},
	} {
		spec := base
		spec.Cols = tc.in
		got, err := NormalizeStrip(spec)
		if err != nil {
			t.Fatalf("cols=%d: %v", tc.in, err)
		}
		if got.Cols != tc.want {
			t.Errorf("cols=%d: got %d, want %d", tc.in, got.Cols, tc.want)
		}
	}
}

func TestNormalizeStripRejectsBadSpans(t *testing.T) {
	if _, err := NormalizeStrip(StripSpec{FromMS: 1, ToMS: 2}); err == nil {
		t.Error("a missing lens should be rejected")
	}
	if _, err := NormalizeStrip(StripSpec{Lens: "l", FromMS: 5, ToMS: 5}); err == nil {
		t.Error("an empty span should be rejected")
	}
	if _, err := NormalizeStrip(StripSpec{Lens: "l", FromMS: 0, ToMS: stripMaxSpanMS + 1}); err == nil {
		t.Error("more than a day should be rejected")
	}
}

// A square frame must still land in a 16:9 cell, otherwise the strip is a row
// of squashed pictures. The crop is centred, so a red top half and a blue
// bottom half should still read red at the top edge and blue at the bottom.
func TestStripCellCropsToSixteenByNine(t *testing.T) {
	const w, h = 400, 400
	rgb := make([]byte, w*h*3)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 3
			if y < h/2 {
				rgb[i], rgb[i+1], rgb[i+2] = 200, 20, 20
			} else {
				rgb[i], rgb[i+1], rgb[i+2] = 20, 20, 200
			}
		}
	}
	cell := stripCell(rgb, w, h)
	if cell == nil {
		t.Fatal("stripCell returned nil")
	}
	b := cell.Bounds()
	if b.Dx() != stripCellW || b.Dy() != stripCellH {
		t.Fatalf("cell is %dx%d, want %dx%d", b.Dx(), b.Dy(), stripCellW, stripCellH)
	}
	top := cell.At(b.Min.X+stripCellW/2, b.Min.Y)
	bottom := cell.At(b.Min.X+stripCellW/2, b.Max.Y-1)
	r, _, bl, _ := top.RGBA()
	if r>>8 < 150 || bl>>8 > 90 {
		t.Errorf("top pixel = r%d b%d, want red", r>>8, bl>>8)
	}
	r, _, bl, _ = bottom.RGBA()
	if bl>>8 < 150 || r>>8 > 90 {
		t.Errorf("bottom pixel = r%d b%d, want blue", r>>8, bl>>8)
	}
}

func TestStripCellRefusesTinyFrames(t *testing.T) {
	if got := stripCell(make([]byte, 10*10*3), 10, 10); got != nil {
		t.Error("a 10x10 frame should be skipped, not stretched to a cell")
	}
}

func TestStretchHitsTheRequestedSize(t *testing.T) {
	src := rgbImage(make([]byte, 8*8*3), 8, 8)
	got := stretch(src, 32, 18)
	if got == nil {
		t.Fatal("stretch returned nil")
	}
	if b := got.Bounds(); b.Dx() != 32 || b.Dy() != 18 {
		t.Fatalf("got %dx%d, want 32x18", b.Dx(), b.Dy())
	}
}

// The cache path must not be served stale forever, and a file that is too small
// to be a real strip (a torn write) must be ignored.
func TestReadStripRejectsStaleAndTinyFiles(t *testing.T) {
	dir := t.TempDir()
	spec := StripSpec{Lens: "l", FromMS: 0, ToMS: 60_000, Cols: 4}
	r := &Runtime{}
	r.cfg.Storage.CacheDir = dir
	path := r.stripPath(spec)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, ok := readStrip(path, spec); ok {
		t.Error("a missing file is not a cache hit")
	}
	if err := os.WriteFile(path, make([]byte, 200), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := readStrip(path, spec); ok {
		t.Error("a 200-byte file is not a strip")
	}
	if err := os.WriteFile(path, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := readStrip(path, spec); !ok {
		t.Error("a fresh 4 KB file should be served")
	}
	old := time.Now().Add(-stripTTL - time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if _, ok := readStrip(path, spec); ok {
		t.Error("a file older than the TTL should be rebuilt")
	}
}

// A span the camera never recorded has no frames to sample. That is an empty
// day, not a broken server: the page asks for the strip every time playback
// opens, so a 500 here painted an error over a day that was simply empty.
func TestStripWithoutFootageIsBlankNotAnError(t *testing.T) {
	dir := t.TempDir()
	spec := StripSpec{Lens: "l", FromMS: 0, ToMS: 86_400_000, Cols: 12}
	r := &Runtime{}
	r.cfg.Storage.CacheDir = dir
	path := r.stripPath(spec)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(emptyMarker(path), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := r.ThumbStrip(context.Background(), spec)
	if err != nil {
		t.Fatalf("an empty span must not be an error: %v", err)
	}
	if st.Frames != 0 {
		t.Errorf("frames = %d, want 0", st.Frames)
	}
	if !st.Cached {
		t.Error("a remembered-empty span should not rebuild")
	}
	img, err := jpeg.Decode(bytes.NewReader(st.JPEG))
	if err != nil {
		t.Fatalf("blank strip is not a JPEG: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 12*stripCellW || b.Dy() != stripCellH {
		t.Errorf("blank strip is %dx%d, want %dx%d", b.Dx(), b.Dy(), 12*stripCellW, stripCellH)
	}
	if st.CellMS != 86_400_000/12 {
		t.Errorf("cell_ms = %d, want %d", st.CellMS, 86_400_000/12)
	}
}

// The emptiness marker must expire quickly: today's empty span stops being
// empty as soon as the camera writes its first segment.
func TestEmptyMarkerExpires(t *testing.T) {
	dir := t.TempDir()
	spec := StripSpec{Lens: "l", FromMS: 0, ToMS: 60_000, Cols: 4}
	r := &Runtime{}
	r.cfg.Storage.CacheDir = dir
	path := r.stripPath(spec)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if emptyStripFresh(path) {
		t.Error("a missing marker is not fresh")
	}
	if err := os.WriteFile(emptyMarker(path), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !emptyStripFresh(path) {
		t.Error("a fresh marker should be honoured")
	}
	old := time.Now().Add(-stripEmptyTTL - time.Second)
	if err := os.Chtimes(emptyMarker(path), old, old); err != nil {
		t.Fatal(err)
	}
	if emptyStripFresh(path) {
		t.Error("an expired marker must be ignored so new footage is picked up")
	}
}
