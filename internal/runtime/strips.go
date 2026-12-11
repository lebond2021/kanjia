// Package runtime: preview strips for the playback timeline.
//
// The timeline knows where the recordings are, but not what they show. A day of
// segments can be thirty hours of an empty yard, and the only way to find out
// was to click into it. This builds one horizontal JPEG — N frames sampled
// across a span, each a 160x90 cell — so the page can paint the shape of the
// day under the timeline in a single request.
//
// Cost is the reason it is a cache and not a per-hover endpoint: every cell is
// one ffmpeg seek (~200-400 ms), so a twelve-cell strip is a few seconds of CPU
// the first time and nothing afterwards. The strip for a past day never
// changes; the strip for today does, which is what the TTL covers.
package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"time"

	"kanjia/internal/thumb"
)

const (
	// stripCellW/H is what the page draws: 16:9 at the same aspect as the
	// camera, small enough that twelve of them still fit under a timeline on a
	// laptop.
	stripCellW = 160
	stripCellH = 90

	stripDefaultCols = 12
	stripMinCols     = 4
	stripMaxCols     = 24

	// stripMaxSpanMS keeps a typo in `from`/`to` from asking for a week of
	// frames: the timeline never shows more than a day at a time.
	stripMaxSpanMS = int64(24 * 60 * 60 * 1000)

	// stripTTL is how long a built strip is served before it is rebuilt. Past
	// days never change, but today's strip grows a cell every couple of hours
	// and there is no cheap way to tell the two apart from the file name.
	stripTTL = 30 * time.Minute

	// stripEmptyTTL is how long "this span has no footage" is remembered.
	//
	// A day the camera did not record has no frames to sample, and that is not a
	// server error: the page asks for a strip on every playback open, so
	// answering 500 made an empty day look broken. The blank strip is returned
	// as a normal image instead, and the marker keeps a reload from spawning
	// twelve ffmpeg seeks to rediscover the same emptiness. It is much shorter
	// than stripTTL because today's emptiness stops being true the moment the
	// camera writes its first segment.
	stripEmptyTTL = 2 * time.Minute
)

// StripSpec is one request for a preview strip.
type StripSpec struct {
	Lens   string
	FromMS int64
	ToMS   int64
	Cols   int
}

// Strip is a built preview strip plus the geometry the page needs to map a
// cursor position back to a time.
type Strip struct {
	JPEG   []byte
	Cols   int
	CellW  int
	CellH  int
	CellMS int64 // milliseconds each cell covers
	Frames int   // cells that actually got a picture
	Cached bool
}

// NormalizeStrip fills in defaults and rejects specs that cannot be served.
// The HTTP layer calls it too, so a bad span is a 400 instead of a 500 from
// the runtime.
func NormalizeStrip(spec StripSpec) (StripSpec, error) {
	if spec.Lens == "" {
		return spec, errors.New("strip: lens is required")
	}
	if spec.ToMS <= spec.FromMS {
		return spec, errors.New("strip: to must be after from")
	}
	if spec.ToMS-spec.FromMS > stripMaxSpanMS {
		return spec, fmt.Errorf("strip: span must be at most %d hours", stripMaxSpanMS/3_600_000)
	}
	if spec.Cols <= 0 {
		spec.Cols = stripDefaultCols
	}
	if spec.Cols < stripMinCols {
		spec.Cols = stripMinCols
	}
	if spec.Cols > stripMaxCols {
		spec.Cols = stripMaxCols
	}
	return spec, nil
}

// stripPath is the cache file for one spec. The span is rounded to the second
// so two requests a few milliseconds apart share a file.
func (r *Runtime) stripPath(spec StripSpec) string {
	name := fmt.Sprintf("%s-%d-%d-%d.jpg",
		sanitizeLens(spec.Lens), spec.FromMS/1000, spec.ToMS/1000, spec.Cols)
	return filepath.Join(r.cfg.Storage.CacheDir, "strips", name)
}

// ThumbStrip returns a preview strip, building it when the cache is cold.
func (r *Runtime) ThumbStrip(ctx context.Context, spec StripSpec) (Strip, error) {
	spec, err := NormalizeStrip(spec)
	if err != nil {
		return Strip{}, err
	}
	path := r.stripPath(spec)
	if st, ok := readStrip(path, spec); ok {
		st.Cached = true
		return st, nil
	}

	// One build at a time: two viewers opening the same day would otherwise run
	// two dozen ffmpeg seeks over the same files for no reason.
	r.stripMu.Lock()
	defer r.stripMu.Unlock()
	if st, ok := readStrip(path, spec); ok {
		st.Cached = true
		return st, nil
	}
	// A span with no footage was already discovered recently: answer the blank
	// strip again instead of seeking twelve times to find nothing.
	if emptyStripFresh(path) {
		st, err := blankStrip(spec)
		if err == nil {
			st.Cached = true
			return st, nil
		}
	}

	st, err := r.buildStrip(ctx, spec, path)
	if err != nil {
		return Strip{}, err
	}
	return st, nil
}

// emptyMarker records that a span had no readable frame at the given time.
func emptyMarker(path string) string { return path + ".empty" }

// emptyStripFresh reports whether the emptiness of this span was recorded
// within stripEmptyTTL.
func emptyStripFresh(path string) bool {
	info, err := os.Stat(emptyMarker(path))
	if err != nil {
		return false
	}
	return time.Since(info.ModTime()) < stripEmptyTTL
}

// blankStrip renders the "no footage here" strip: the same geometry with every
// cell left as background, so the page draws an empty row instead of a hole.
func blankStrip(spec StripSpec) (Strip, error) {
	out := image.NewRGBA(image.Rect(0, 0, spec.Cols*stripCellW, stripCellH))
	draw.Draw(out, out.Bounds(),
		image.NewUniform(color.RGBA{R: 0x0b, G: 0x12, B: 0x20, A: 0xff}), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: 72}); err != nil {
		return Strip{}, fmt.Errorf("strip: encode blank: %w", err)
	}
	return Strip{
		JPEG:   buf.Bytes(),
		Cols:   spec.Cols,
		CellW:  stripCellW,
		CellH:  stripCellH,
		CellMS: (spec.ToMS - spec.FromMS) / int64(spec.Cols),
		Frames: 0,
	}, nil
}

// readStrip serves a cached file when it is still fresh.
func readStrip(path string, spec StripSpec) (Strip, bool) {
	info, err := os.Stat(path)
	if err != nil || info.Size() < 1024 {
		return Strip{}, false
	}
	if time.Since(info.ModTime()) > stripTTL {
		return Strip{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Strip{}, false
	}
	return Strip{
		JPEG:   data,
		Cols:   spec.Cols,
		CellW:  stripCellW,
		CellH:  stripCellH,
		CellMS: (spec.ToMS - spec.FromMS) / int64(spec.Cols),
	}, true
}

// buildStrip samples one frame per cell and writes the result to the cache.
func (r *Runtime) buildStrip(ctx context.Context, spec StripSpec, path string) (Strip, error) {
	span := spec.ToMS - spec.FromMS
	cellMS := span / int64(spec.Cols)
	out := image.NewRGBA(image.Rect(0, 0, spec.Cols*stripCellW, stripCellH))
	blank := image.NewUniform(color.RGBA{R: 0x0b, G: 0x12, B: 0x20, A: 0xff})
	draw.Draw(out, out.Bounds(), blank, image.Point{}, draw.Src)

	frames := 0
	for i := 0; i < spec.Cols; i++ {
		// The middle of the cell, not its edge: a cell boundary is where a
		// segment is most likely to have just rotated.
		atMS := spec.FromMS + span*(2*int64(i)+1)/(2*int64(spec.Cols))
		rgb, w, h, err := r.nativeFrame(ctx, spec.Lens, time.UnixMilli(atMS))
		if err != nil {
			continue
		}
		cell := stripCell(rgb, w, h)
		if cell == nil {
			continue
		}
		dst := image.Rect(i*stripCellW, 0, (i+1)*stripCellW, stripCellH)
		draw.Draw(out, dst, cell, cell.Bounds().Min, draw.Src)
		frames++
	}
	if frames == 0 {
		// Not an error: a day the camera did not record is a blank strip. Cache
		// the fact for a short while (see stripEmptyTTL) and answer with the
		// same geometry so the page can still map a cursor to a time.
		if dir := filepath.Dir(path); dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return Strip{}, fmt.Errorf("strip: cache dir: %w", err)
			}
		}
		if err := os.WriteFile(emptyMarker(path), []byte(time.Now().UTC().Format(time.RFC3339)), 0o644); err != nil {
			return Strip{}, fmt.Errorf("strip: empty marker: %w", err)
		}
		return blankStrip(spec)
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: 72}); err != nil {
		return Strip{}, fmt.Errorf("strip: encode: %w", err)
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return Strip{}, fmt.Errorf("strip: cache dir: %w", err)
		}
	}
	// Write-then-rename: a half-written file that happens to be older than the
	// TTL check would be served as a strip with a torn edge.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return Strip{}, fmt.Errorf("strip: write: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return Strip{}, fmt.Errorf("strip: rename: %w", err)
	}

	return Strip{
		JPEG:   buf.Bytes(),
		Cols:   spec.Cols,
		CellW:  stripCellW,
		CellH:  stripCellH,
		CellMS: cellMS,
		Frames: frames,
	}, nil
}

// stripCell turns one RGB frame into a cell: centre-cropped to 16:9 so cells
// line up even when a camera reports 4:3, then box-filtered down.
func stripCell(rgb []byte, w, h int) image.Image {
	if w < 32 || h < 32 || len(rgb) < w*h*3 {
		return nil
	}
	src := rgbImage(rgb, w, h)
	ar := float64(stripCellW) / float64(stripCellH)
	cw, ch := w, int(math.Round(float64(w)/ar))
	if ch > h {
		ch = h
		cw = int(math.Round(float64(h) * ar))
	}
	if cw <= 0 || ch <= 0 {
		return nil
	}
	x0, y0 := (w-cw)/2, (h-ch)/2
	sub := src.SubImage(image.Rect(x0, y0, x0+cw, y0+ch))

	if small := thumb.Downscale(sub, stripCellW); small != nil {
		if small.Bounds().Dy() == stripCellH {
			return small
		}
		return stretch(small, stripCellW, stripCellH)
	}
	// Already narrower than a cell (a 320x180 preview, say): scale up rather
	// than leave a hole.
	return stretch(sub, stripCellW, stripCellH)
}

// rgbImage wraps a packed RGB buffer as an image.RGBA so image/draw can use it.
func rgbImage(rgb []byte, w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i, j := 0, 0; i+2 < len(rgb); i, j = i+3, j+4 {
		img.Pix[j+0] = rgb[i+0]
		img.Pix[j+1] = rgb[i+1]
		img.Pix[j+2] = rgb[i+2]
		img.Pix[j+3] = 0xff
	}
	return img
}

// stretch resamples with nearest-neighbour. It is only used for the last pixel
// or two of aspect correction, where a box filter buys nothing.
func stretch(src image.Image, w, h int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		sy := b.Min.Y + y*sh/h
		row := dst.Pix[y*dst.Stride:]
		for x := 0; x < w; x++ {
			sx := b.Min.X + x*sw/w
			r, g, bl, a := src.At(sx, sy).RGBA()
			row[x*4+0] = byte(r >> 8)
			row[x*4+1] = byte(g >> 8)
			row[x*4+2] = byte(bl >> 8)
			row[x*4+3] = byte(a >> 8)
		}
	}
	return dst
}
