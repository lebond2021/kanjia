// Package face runs two ONNX models: YuNet for face detection and SFace for
// 128-dimensional embeddings. It deliberately keeps everything local: frames,
// crops and vectors never leave the machine.
package face

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
)

// Box is a pixel-space rectangle.
type Box struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Face is one detected face with its five landmarks (right eye, left eye, nose,
// right mouth corner, left mouth corner), all in source-image pixels.
type Face struct {
	Box       Box
	Score     float64
	Landmarks [5][2]float64
}

// ErrNoFace is returned when a crop contains no usable face.
var ErrNoFace = errors.New("face: no face found")

// arcFaceTemplate is the 112x112 reference used by SFace/ArcFace training.
var arcFaceTemplate = [5][2]float64{
	{38.2946, 51.6963},
	{73.5318, 51.5014},
	{56.0252, 71.7366},
	{41.5493, 92.3655},
	{70.7299, 92.2041},
}

// similarity solves the least-squares similarity transform
//
//	x' = a*x - b*y + tx
//	y' = b*x + a*y + ty
//
// mapping src onto dst (Umeyama without reflection).
func similarity(src, dst [5][2]float64) (a, b, tx, ty float64) {
	var sx, sy, dx, dy float64
	for i := 0; i < 5; i++ {
		sx += src[i][0]
		sy += src[i][1]
		dx += dst[i][0]
		dy += dst[i][1]
	}
	sx, sy, dx, dy = sx/5, sy/5, dx/5, dy/5
	var num, den float64
	for i := 0; i < 5; i++ {
		px, py := src[i][0]-sx, src[i][1]-sy
		qx, qy := dst[i][0]-dx, dst[i][1]-dy
		num += px*qx + py*qy
		den += px*px + py*py
	}
	if den == 0 {
		return 0, 0, 0, 0
	}
	a = num / den
	b = 0
	for i := 0; i < 5; i++ {
		px, py := src[i][0]-sx, src[i][1]-sy
		qx, qy := dst[i][0]-dx, dst[i][1]-dy
		b += px*qy - py*qx
	}
	b /= den
	tx = dx - (a*sx - b*sy)
	ty = dy - (b*sx + a*sy)
	return
}

// alignFace warps the source RGB image so the five landmarks land on the
// ArcFace template, returning a 112x112 RGB buffer.
func alignFace(rgb []byte, w, h int, landmarks [5][2]float64) ([]byte, error) {
	a, b, tx, ty := similarity(landmarks, arcFaceTemplate)
	if a == 0 && b == 0 {
		return nil, ErrNoFace
	}
	// Inverse of the similarity transform, used to sample the source.
	det := a*a + b*b
	if det < 1e-9 {
		return nil, ErrNoFace
	}
	ia, ib := a/det, -b/det
	// x = ia*(x'-tx) - ib*(y'-ty); y = ib*(x'-tx) + ia*(y'-ty)
	const size = 112
	out := make([]byte, size*size*3)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx := float64(x) + 0.5 - tx
			dy := float64(y) + 0.5 - ty
			sx := ia*dx - ib*dy
			sy := ib*dx + ia*dy
			r, g, bl := bilinear(rgb, w, h, sx, sy)
			o := (y*size + x) * 3
			out[o], out[o+1], out[o+2] = r, g, bl
		}
	}
	return out, nil
}

// Align warps one detected face onto the 112x112 ArcFace template.
//
// The recogniser uses this internally. It is exported so the runtime can save
// exactly the pixels the model was fed: a picker that shows the raw detector box
// asks the operator to judge a crop the model never saw, and a box that is half
// hair looks like a different person to a human too.
func Align(rgb []byte, w, h int, f Face) ([]byte, error) {
	return alignFace(rgb, w, h, f.Landmarks)
}

func bilinear(rgb []byte, w, h int, x, y float64) (byte, byte, byte) {
	if x < 0 || y < 0 || x >= float64(w-1) || y >= float64(h-1) {
		// Clamp to the edge instead of wrapping; a landmark at the border is
		// still usable, a wrapped pixel is garbage.
		x = math.Max(0, math.Min(float64(w-1), x))
		y = math.Max(0, math.Min(float64(h-1), y))
	}
	x0, y0 := int(x), int(y)
	x1, y1 := x0+1, y0+1
	if x1 >= w {
		x1 = w - 1
	}
	if y1 >= h {
		y1 = h - 1
	}
	fx, fy := x-float64(x0), y-float64(y0)
	at := func(px, py int) (float64, float64, float64) {
		o := (py*w + px) * 3
		return float64(rgb[o]), float64(rgb[o+1]), float64(rgb[o+2])
	}
	r00, g00, b00 := at(x0, y0)
	r10, g10, b10 := at(x1, y0)
	r01, g01, b01 := at(x0, y1)
	r11, g11, b11 := at(x1, y1)
	mix := func(v00, v10, v01, v11 float64) byte {
		v := (v00*(1-fx)+v10*fx)*(1-fy) + (v01*(1-fx)+v11*fx)*fy
		if v < 0 {
			v = 0
		}
		if v > 255 {
			v = 255
		}
		return byte(v + 0.5)
	}
	return mix(r00, r10, r01, r11), mix(g00, g10, g01, g11), mix(b00, b10, b01, b11)
}

// ResizeRGB resizes an RGB24 buffer with bilinear sampling. It is exported so
// callers can upscale a region of interest before detection.
func ResizeRGB(src []byte, sw, sh, w, h int) []byte {
	if sw <= 0 || sh <= 0 || w <= 0 || h <= 0 || len(src) < sw*sh*3 {
		return nil
	}
	return resizeRGB(src, sw, sh, w, h)
}

// resizeRGB resizes an RGB buffer to w x h with bilinear sampling.
func resizeRGB(src []byte, sw, sh, w, h int) []byte {
	out := make([]byte, w*h*3)
	for y := 0; y < h; y++ {
		sy := (float64(y)+0.5)*float64(sh)/float64(h) - 0.5
		for x := 0; x < w; x++ {
			sx := (float64(x)+0.5)*float64(sw)/float64(w) - 0.5
			r, g, b := bilinear(src, sw, sh, sx, sy)
			o := (y*w + x) * 3
			out[o], out[o+1], out[o+2] = r, g, b
		}
	}
	return out
}

// cropRGB extracts a rectangle (clamped) from an RGB buffer.
func cropRGB(src []byte, w, h int, bx Box) ([]byte, int, int, error) {
	x0 := int(math.Floor(bx.X))
	y0 := int(math.Floor(bx.Y))
	x1 := int(math.Ceil(bx.X + bx.W))
	y1 := int(math.Ceil(bx.Y + bx.H))
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > w {
		x1 = w
	}
	if y1 > h {
		y1 = h
	}
	cw, ch := x1-x0, y1-y0
	if cw <= 0 || ch <= 0 {
		return nil, 0, 0, ErrNoFace
	}
	out := make([]byte, cw*ch*3)
	for y := 0; y < ch; y++ {
		copy(out[y*cw*3:(y+1)*cw*3], src[((y0+y)*w+x0)*3:((y0+y)*w+x1)*3])
	}
	return out, cw, ch, nil
}

// toRGBA is used by the diagnostic endpoint to draw boxes on a JPEG.
func toRGBA(rgb []byte, w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			o := (y*w + x) * 3
			img.SetRGBA(x, y, color.RGBA{R: rgb[o], G: rgb[o+1], B: rgb[o+2], A: 255})
		}
	}
	return img
}

func drawRect(img *image.RGBA, b Box, c color.RGBA) {
	x0, y0 := int(b.X), int(b.Y)
	x1, y1 := int(b.X+b.W), int(b.Y+b.H)
	for x := x0; x <= x1; x++ {
		for _, y := range []int{y0, y1} {
			if image.Pt(x, y).In(img.Rect) {
				img.SetRGBA(x, y, c)
			}
		}
	}
	for y := y0; y <= y1; y++ {
		for _, x := range []int{x0, x1} {
			if image.Pt(x, y).In(img.Rect) {
				img.SetRGBA(x, y, c)
			}
		}
	}
}

func describe(b Box) string {
	return fmt.Sprintf("%.0fx%.0f", b.W, b.H)
}

// Describe summarises detections for logs and probe tools.
func Describe(faces []Face) string {
	if len(faces) == 0 {
		return "-"
	}
	out := ""
	for i, f := range faces {
		if i > 0 {
			out += " "
		}
		out += fmt.Sprintf("#%d %.2f %s", i, f.Score, describe(f.Box))
	}
	return out
}

// DrawRect paints a 1px rectangle outline onto an RGBA image (runtime overlay).
func DrawRect(img *image.RGBA, b Box, c color.RGBA) { drawRect(img, b, c) }

// AlignFace returns the 112×112 aligned crop used by the recognizer.
func AlignFace(rgb []byte, w, h int, f Face) ([]byte, error) {
	return alignFace(rgb, w, h, f.Landmarks)
}

// CropRGB extracts a rectangle from an RGB buffer (exported for the runtime's
// face thumbnails).
func CropRGB(src []byte, w, h int, bx Box) ([]byte, int, int) {
	out, cw, ch, err := cropRGB(src, w, h, bx)
	if err != nil {
		return nil, 0, 0
	}
	return out, cw, ch
}

// ToRGBA converts an RGB buffer for JPEG encoding.
func ToRGBA(rgb []byte, w, h int) *image.RGBA { return toRGBA(rgb, w, h) }

// PadRGB grows an image by frac of its size on every side, repeating the edge
// pixels. Stored face crops are cut tight around the head; detectors that want
// some context around the face find nothing in them, so the rebuild pastes the
// crop back into a slightly larger canvas before trying again.
func PadRGB(src []byte, w, h int, frac float64) ([]byte, int, int) {
	if frac <= 0 || w <= 0 || h <= 0 || len(src) < w*h*3 {
		return src, w, h
	}
	px := int(float64(w)*frac + 0.5)
	py := int(float64(h)*frac + 0.5)
	if px < 1 && py < 1 {
		return src, w, h
	}
	pw, ph := w+2*px, h+2*py
	out := make([]byte, pw*ph*3)
	for y := 0; y < ph; y++ {
		sy := y - py
		if sy < 0 {
			sy = 0
		}
		if sy >= h {
			sy = h - 1
		}
		for x := 0; x < pw; x++ {
			sx := x - px
			if sx < 0 {
				sx = 0
			}
			if sx >= w {
				sx = w - 1
			}
			copy(out[(y*pw+x)*3:(y*pw+x)*3+3], src[(sy*w+sx)*3:(sy*w+sx)*3+3])
		}
	}
	return out, pw, ph
}
