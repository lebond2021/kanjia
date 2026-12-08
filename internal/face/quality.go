package face

import "math"

// Quality describes how usable a crop is for recognition. It is deliberately
// separate from the detector score: a face can be a confident detection and
// still be a useless sample (motion blur, half turned away, backlit silhouette).
//
// Every field is on a 0..1 scale except Brightness, which is mean luma 0..255.
type Quality struct {
	Sharpness  float64 `json:"sharpness"`
	Brightness float64 `json:"brightness"`
	Frontality float64 `json:"frontality"`
	// Saturation is mean chroma of the crop. Night mode (IR illuminators, no
	// colour filter) collapses it near zero, and an ArcFace vector built from a
	// grey face is not comparable with the daylight vectors in the library.
	Saturation float64 `json:"saturation"`
	// Geometry is how much the five landmarks look like a face at all: eyes
	// level and a plausible distance apart, nose between and below them, mouth
	// under the nose. A detector will happily put a box on a shirt collar and
	// invent landmarks for it; those landmarks do not hold this shape, and the
	// sharpness term alone (fabric is full of edges) used to let them through.
	Geometry float64 `json:"geometry"`
	Night    bool    `json:"night"`
	Score    float64 `json:"score"`
}

// Score measures one crop. Sharpness is a Tenengrad energy on the grey crop,
// frontality comes from where the nose sits between the eyes, and the total
// weights sharpness highest because a blurred face defeats every model.
func Score(rgb []byte, w, h int, f Face) Quality {
	q := Quality{Brightness: faceMean(rgb, w, h, f.Box)}
	q.Sharpness = tenengrad(rgb, w, h, f.Box)
	q.Frontality = frontality(f.Landmarks)
	q.Geometry = geometry(f)
	q.Saturation = roundQ(saturation(rgb, w, h, f.Box))
	q.Night = q.Saturation < nightSaturation && q.Brightness > 50
	exposure := 1 - math.Abs(q.Brightness-118)/118
	if exposure < 0 {
		exposure = 0
	}
	// Geometry carries as much weight as sharpness now: a blurred real face can
	// be enrolled after a better frame arrives, but a crisp crop that is not a
	// face at all is pure noise in the picker and in the vector store.
	q.Score = roundQ(0.35*q.Sharpness + 0.2*q.Frontality + 0.15*exposure + 0.3*q.Geometry)
	q.Sharpness = roundQ(q.Sharpness)
	q.Brightness = float64(int(q.Brightness*10+0.5)) / 10
	q.Frontality = roundQ(q.Frontality)
	return q
}

// geometry scores the landmark constellation as a face, independent of how
// sharp or how frontal it is. Landmark order is the ArcFace template: left eye,
// right eye, nose, left mouth, right mouth.
func geometry(f Face) float64 {
	l := f.Landmarks
	dx, dy := l[1][0]-l[0][0], l[1][1]-l[0][1]
	eyeDist := math.Hypot(dx, dy)
	if eyeDist < 2 || f.Box.W <= 0 || f.Box.H <= 0 {
		return 0
	}
	// Eyes sit about 0.3-0.6 of the box width apart on a real detection. Far
	// outside that range the box and the landmarks disagree about what a face is.
	ratio := eyeDist / f.Box.W
	eyeRatio := 1.0
	switch {
	case ratio < 0.3:
		eyeRatio = ratio / 0.3
	case ratio > 0.62:
		eyeRatio = 1 - (ratio-0.62)/0.5
	}
	if eyeRatio < 0 {
		eyeRatio = 0
	}
	level := 1 - math.Min(1, math.Abs(dy)/eyeDist/0.35)
	midX := (l[0][0] + l[1][0]) / 2
	midY := (l[0][1] + l[1][1]) / 2
	noseX := 1 - math.Min(1, math.Abs(l[2][0]-midX)/eyeDist/0.4)
	noseDown := 0.0
	if l[2][1] > midY {
		noseDown = 1 - math.Min(1, (l[2][1]-midY)/eyeDist/1.3)
	}
	mouthY := (l[3][1] + l[4][1]) / 2
	mouthDown := 0.0
	if mouthY > l[2][1] {
		mouthDown = 1 - math.Min(1, (mouthY-l[2][1])/eyeDist/1.3)
	}
	return roundQ(0.2*eyeRatio + 0.2*level + 0.25*noseX + 0.15*noseDown + 0.2*mouthDown)
}

// nightSaturation is the chroma below which a frame is night vision rather than
// a dim colour scene. Measured on this installation: daylight faces sit at
// 0.12-0.35, the IR frames at 0.01-0.04.
const nightSaturation = 0.06

// saturation is the mean (max-min)/max of the three channels over a box: 0 for
// grey, approaching 1 for a saturated colour.
func saturation(rgb []byte, w, h int, b Box) float64 {
	x0, y0, x1, y1 := boxBounds(w, h, b)
	if x1 <= x0 || y1 <= y0 {
		return 0
	}
	var sum float64
	var n int
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := (y*w + x) * 3
			r, g, bl := float64(rgb[i]), float64(rgb[i+1]), float64(rgb[i+2])
			mx := math.Max(r, math.Max(g, bl))
			mn := math.Min(r, math.Min(g, bl))
			if mx > 0 {
				sum += (mx - mn) / mx
			}
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

func roundQ(v float64) float64 { return float64(int(v*1000+0.5)) / 1000 }

// faceMean is the mean luma of a box, the same measurement the night gate uses.
func faceMean(rgb []byte, w, h int, b Box) float64 {
	x0, y0, x1, y1 := boxBounds(w, h, b)
	if x1 <= x0 || y1 <= y0 {
		return 0
	}
	var sum, n int
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := (y*w + x) * 3
			sum += (int(rgb[i]) + int(rgb[i+1]) + int(rgb[i+2])) / 3
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return float64(sum) / float64(n)
}

// tenengrad is the mean squared gradient magnitude, mapped into 0..1 with a
// soft knee. A sharp 112 px crop lands near 0.8, heavy motion blur near 0.2.
func tenengrad(rgb []byte, w, h int, b Box) float64 {
	x0, y0, x1, y1 := boxBounds(w, h, b)
	if x1-x0 < 3 || y1-y0 < 3 {
		return 0
	}
	grey := func(x, y int) float64 {
		i := (y*w + x) * 3
		return float64(int(rgb[i])+int(rgb[i+1])+int(rgb[i+2])) / 3
	}
	var sum float64
	var n int
	for y := y0 + 1; y < y1-1; y += 2 {
		for x := x0 + 1; x < x1-1; x += 2 {
			gx := grey(x+1, y) - grey(x-1, y)
			gy := grey(x, y+1) - grey(x, y-1)
			sum += gx*gx + gy*gy
			n++
		}
	}
	if n == 0 {
		return 0
	}
	energy := sum / float64(n)
	return energy / (energy + 900)
}

// frontality compares the nose position with the eye line. Landmark order is
// left eye, right eye, nose, left mouth, right mouth — the arcFace template.
// A frontal face has the nose centred (yaw 0) and 0.57 eye distances below the
// eyes; turning the head moves it sideways, tilting moves it up or down.
func frontality(lm [5][2]float64) float64 {
	eyeDX := lm[1][0] - lm[0][0]
	eyeDY := lm[1][1] - lm[0][1]
	dist := math.Hypot(eyeDX, eyeDY)
	if dist < 4 {
		return 0
	}
	midX := (lm[0][0] + lm[1][0]) / 2
	midY := (lm[0][1] + lm[1][1]) / 2
	yaw := math.Abs(lm[2][0]-midX) / dist
	pitch := math.Abs((lm[2][1]-midY)/dist-0.57) / 0.57
	yawScore := 1 - yaw/0.45
	pitchScore := 1 - pitch/0.9
	if yawScore < 0 {
		yawScore = 0
	}
	if pitchScore < 0 {
		pitchScore = 0
	}
	// The worse axis decides: a face turned 40 degrees sideways is a profile
	// even if it is not looking up at all, and weighting the two would let a
	// perfect yaw hide a head tilted so far back the eyes are gone.
	if pitchScore < yawScore {
		return pitchScore
	}
	return yawScore
}

func boxBounds(w, h int, b Box) (int, int, int, int) {
	x0 := int(math.Max(0, b.X))
	y0 := int(math.Max(0, b.Y))
	x1 := int(math.Min(float64(w), b.X+b.W))
	y1 := int(math.Min(float64(h), b.Y+b.H))
	return x0, y0, x1, y1
}
