package decode

// Gray downsamples an RGB24 image to a smaller grayscale buffer by averaging
// source pixels per destination pixel. It is used by the motion detector, which
// only needs a 160x90 luminance grid.
func Gray(rgb []byte, w, h, outW, outH int) []byte {
	if w <= 0 || h <= 0 || outW <= 0 || outH <= 0 {
		return nil
	}
	if len(rgb) < w*h*3 {
		return nil
	}
	out := make([]byte, outW*outH)
	for y := 0; y < outH; y++ {
		y0 := y * h / outH
		y1 := (y + 1) * h / outH
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < outW; x++ {
			x0 := x * w / outW
			x1 := (x + 1) * w / outW
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var sum, n int
			for yy := y0; yy < y1; yy++ {
				row := rgb[yy*w*3:]
				for xx := x0; xx < x1; xx++ {
					// ITU-R BT.601 luma approximation on 8-bit sRGB.
					sum += int(row[xx*3])*77 + int(row[xx*3+1])*150 + int(row[xx*3+2])*29
					n++
				}
			}
			if n > 0 {
				out[y*outW+x] = byte(sum / (n * 256))
			}
		}
	}
	return out
}
