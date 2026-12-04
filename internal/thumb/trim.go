package thumb

import "image"

// Trim removes the uniform dark bars a letterboxed picture carries at the top
// and bottom. Thumbnails recorded before the encoder learned to crop them are
// square with the picture in the middle; trimming them here means the served
// bytes match what the card shows, instead of relying on object-fit to hide the
// bars.
//
// Only the outer quarter of each edge is examined, and a crop that would remove
// more than half the height is refused, so a genuinely dark scene stays whole.
func Trim(src image.Image) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 8 || h < 8 {
		return src
	}

	darkRow := func(y int) bool {
		sum, mn, mx := 0, 255, 0
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := src.At(x, y).RGBA()
			v := int((r>>8)*299+(g>>8)*587+(bl>>8)*114) / 1000
			sum += v
			if v < mn {
				mn = v
			}
			if v > mx {
				mx = v
			}
		}
		mean := sum / w
		return mean < 6 && mx-mn < 6
	}

	top := 0
	for top < h/4 && darkRow(b.Min.Y+top) {
		top++
	}
	bottom := h
	for bottom > h*3/4 && darkRow(b.Min.Y+bottom-1) {
		bottom--
	}
	// Hitting the scan limit means the dark band may run deeper than a
	// letterbox ever does: that is a dark picture, not padding.
	if top >= h/4 || bottom <= h*3/4 {
		return src
	}
	if bottom-top < h/2 {
		return src
	}
	if top == 0 && bottom == h {
		return src
	}
	return cropRect(src, b.Min.X, b.Min.Y+top, w, bottom-top)
}

// cropRect returns the sub-image as a standalone image so callers can encode it
// without dragging the original along.
func cropRect(src image.Image, x, y, w, h int) image.Image {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	b := src.Bounds()
	for j := 0; j < h; j++ {
		for i := 0; i < w; i++ {
			dst.Set(i, j, src.At(b.Min.X+x+i, b.Min.Y+y+j))
		}
	}
	return dst
}
