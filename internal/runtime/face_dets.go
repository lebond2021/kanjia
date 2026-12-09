package runtime

import (
	"image"
	_ "image/jpeg" // the event thumbnails are JPEG
	"os"

	"kanjia/internal/ai"
)

// normalizeDets turns pixel-space boxes into 0..1.
//
// Event rows store their detections in the pixel space of the thumbnail they
// were cut from, but a backfill reads a different frame — the full-resolution
// segment. Comparing a face in segment coordinates with a person box in
// thumbnail coordinates rejects every real face as "no person", which is
// exactly what the rescan was doing.
func normalizeDets(dets []ai.Detection, w, h int) []ai.Detection {
	if len(dets) == 0 || w <= 0 || h <= 0 {
		return dets
	}
	out := make([]ai.Detection, len(dets))
	copy(out, dets)
	for i := range out {
		b := &out[i].Box
		if b.X <= 1.5 && b.Y <= 1.5 && b.W <= 1.5 && b.H <= 1.5 {
			continue
		}
		b.X /= float64(w)
		b.Y /= float64(h)
		b.W /= float64(w)
		b.H /= float64(h)
	}
	return out
}

// imageSize reads the header only: the caller needs the thumbnail's dimensions
// to rescale detections, not its pixels.
func imageSize(path string) (int, int) {
	fh, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer fh.Close()
	cfg, _, err := image.DecodeConfig(fh)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}
