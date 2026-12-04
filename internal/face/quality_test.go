package face

import "testing"

// checker draws a high-contrast grid, the sharpest thing a synthetic frame can
// be, so the sharpness score has something to climb towards.
func checker(w, h int) []byte {
	rgb := make([]byte, w*h*3)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := byte(40)
			if (x/4+y/4)%2 == 0 {
				v = 210
			}
			i := (y*w + x) * 3
			rgb[i], rgb[i+1], rgb[i+2] = v, v, v
		}
	}
	return rgb
}

func TestQualityRanksSharpAboveBlurred(t *testing.T) {
	w, h := 96, 96
	sharp := Score(checker(w, h), w, h, Face{Box: Box{X: 8, Y: 8, W: 80, H: 80}, Landmarks: frontal(48, 48)})

	// A flat grey frame has no gradient at all: that is the blur extreme.
	flat := make([]byte, w*h*3)
	for i := range flat {
		flat[i] = 118
	}
	blur := Score(flat, w, h, Face{Box: Box{X: 8, Y: 8, W: 80, H: 80}, Landmarks: frontal(48, 48)})

	if sharp.Sharpness <= 0.5 {
		t.Fatalf("sharp crop scored %0.2f, want > 0.5", sharp.Sharpness)
	}
	if blur.Sharpness >= 0.05 {
		t.Fatalf("flat crop scored %0.2f, want ~0", blur.Sharpness)
	}
	if sharp.Score <= blur.Score {
		t.Fatalf("sharp %0.2f should beat flat %0.2f", sharp.Score, blur.Score)
	}
}

func TestQualityFrontalityFollowsTheNose(t *testing.T) {
	front := frontality(frontal(50, 50))
	turned := frontality([5][2]float64{{30, 50}, {70, 50}, {66, 74}, {36, 84}, {62, 84}})
	down := frontality([5][2]float64{{30, 50}, {70, 50}, {50, 92}, {36, 100}, {62, 100}})

	if front < 0.9 {
		t.Fatalf("frontal scored %0.2f, want >= 0.9", front)
	}
	if turned > 0.5 {
		t.Fatalf("turned scored %0.2f, want < 0.5", turned)
	}
	if down > 0.6 {
		t.Fatalf("looking down scored %0.2f, want < 0.6", down)
	}
	if front <= turned || front <= down {
		t.Fatalf("frontal %0.2f must beat turned %0.2f and down %0.2f", front, turned, down)
	}
}

// frontal builds the five arcFace landmarks for a face centred at cx, cy with a
// 40 px eye distance.
func frontal(cx, cy int) [5][2]float64 {
	fx, fy := float64(cx), float64(cy)
	return [5][2]float64{
		{fx - 20, fy - 12}, {fx + 20, fy - 12}, {fx, fy + 10},
		{fx - 14, fy + 24}, {fx + 14, fy + 24},
	}
}
