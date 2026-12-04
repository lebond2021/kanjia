// Package thumb scales event thumbnails down to the size the grid draws.
//
// The camera hands us 960x960 JPEGs. A card is about 232 px wide, so serving
// the original spends four times the bytes on pixels nobody sees: a page of
// sixty cards came to roughly 7 MB, which on a phone over the LAN is a grid of
// empty boxes for a second or two.
package thumb

import (
	"image"
	"image/draw"
	"math"
)

// Downscale returns src resized to width with the height kept proportional,
// using a box filter: each destination pixel is the mean of the source block it
// covers. That is the correct filter for a 2-4x reduction, and it is cheap
// enough to run per request without a cache.
//
// It returns nil when src already fits (width <= 0 or width >= src width), so
// the caller can serve the stored file untouched.
func Downscale(src image.Image, width int) *image.RGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if width <= 0 || sw <= 0 || sh <= 0 || width >= sw {
		return nil
	}
	height := int(math.Round(float64(width) * float64(sh) / float64(sw)))
	if height < 1 {
		height = 1
	}

	// Normalise the source into 8-bit RGBA: JPEG never has alpha, but a PNG
	// cover can, and the loop below averages plain byte channels.
	in := image.NewRGBA(image.Rect(0, 0, sw, sh))
	draw.Draw(in, in.Bounds(), src, b.Min, draw.Src)

	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		y0, y1 := y*sh/height, (y+1)*sh/height
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < width; x++ {
			x0, x1 := x*sw/width, (x+1)*sw/width
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var r, g, bl, a, n uint64
			for yy := y0; yy < y1; yy++ {
				row := in.Pix[yy*in.Stride:]
				for xx := x0; xx < x1; xx++ {
					p := row[xx*4:]
					r += uint64(p[0])
					g += uint64(p[1])
					bl += uint64(p[2])
					a += uint64(p[3])
					n++
				}
			}
			o := dst.Pix[y*dst.Stride+x*4:]
			o[0] = uint8(r / n)
			o[1] = uint8(g / n)
			o[2] = uint8(bl / n)
			o[3] = uint8(a / n)
		}
	}
	return dst
}
