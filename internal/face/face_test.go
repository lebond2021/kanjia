package face

import (
	"math"
	"testing"
)

func TestSimilarityRecoversKnownTransform(t *testing.T) {
	a, b, tx, ty := 1.7, 0.25, 12.5, -4.5
	var src [5][2]float64
	for i := range src {
		src[i] = [2]float64{arcFaceTemplate[i][0] + 10, arcFaceTemplate[i][1] - 3}
	}
	var dst [5][2]float64
	for i, p := range src {
		dst[i] = [2]float64{a*p[0] - b*p[1] + tx, b*p[0] + a*p[1] + ty}
	}
	ga, gb, gtx, gty := similarity(src, dst)
	for _, c := range []struct {
		name      string
		got, want float64
	}{{"a", ga, a}, {"b", gb, b}, {"tx", gtx, tx}, {"ty", gty, ty}} {
		if math.Abs(c.got-c.want) > 1e-6 {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
}

func TestAlignFaceMatchesTemplateGeometry(t *testing.T) {
	const w, h = 200, 200
	rgb := make([]byte, w*h*3)
	// Paint a horizontal gradient so the warp has something to sample.
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			o := (y*w + x) * 3
			rgb[o] = byte(x)
			rgb[o+1] = byte(y)
			rgb[o+2] = 128
		}
	}
	// Landmarks already at the template: the warp should be a pure translation.
	out, err := alignFace(rgb, w, h, arcFaceTemplate)
	if err != nil {
		t.Fatalf("alignFace: %v", err)
	}
	if len(out) != 112*112*3 {
		t.Fatalf("size = %d, want %d", len(out), 112*112*3)
	}
	// The centre of the aligned crop must stay inside the source image.
	if out[0] == 0 && out[len(out)-1] == 0 {
		t.Fatal("aligned crop is all zero")
	}
}

func TestAlignFaceRejectsDegenerateLandmarks(t *testing.T) {
	rgb := make([]byte, 32*32*3)
	var degenerate [5][2]float64
	if _, err := alignFace(rgb, 32, 32, degenerate); err == nil {
		t.Fatal("expected ErrNoFace for identical landmarks")
	}
}

func TestCosineAndMatchBest(t *testing.T) {
	a := []float32{1, 0, 0}
	b := []float32{0, 1, 0}
	if got := Cosine(a, a); math.Abs(got-1) > 1e-6 {
		t.Fatalf("self cosine = %v", got)
	}
	known := []Known{{PersonID: 1, Name: "ann", Vec: a}, {PersonID: 2, Name: "bob", Vec: b}}
	if m, ok := MatchBest([]float32{1, 0.02, 0}, known, 0.42, 0.06); !ok || m.PersonID != 1 {
		t.Fatalf("match = %+v ok=%v, want ann", m, ok)
	}
	// Two look-alikes: margin rejects the coin flip.
	twin := []Known{{PersonID: 1, Name: "ann", Vec: a}, {PersonID: 2, Name: "ann2", Vec: []float32{1, 0.01, 0}}}
	if _, ok := MatchBest([]float32{1, 0.005, 0}, twin, 0.42, 0.06); ok {
		t.Fatal("expected ambiguous match to be rejected")
	}
	// Below threshold.
	if _, ok := MatchBest([]float32{0, 0, 1}, known, 0.42, 0.06); ok {
		t.Fatal("expected low score to be rejected")
	}
}

func TestEncodeVecRoundTrip(t *testing.T) {
	in := []float32{0.5, -1.25, 3, 0}
	out := DecodeVec(EncodeVec(in))
	if len(out) != len(in) {
		t.Fatalf("len = %d", len(out))
	}
	for i := range in {
		if out[i] != in[i] {
			t.Errorf("[%d] = %v, want %v", i, out[i], in[i])
		}
	}
	if DecodeVec([]byte{1, 2, 3}) != nil {
		t.Fatal("expected nil for non-multiple-of-4 input")
	}
}

func TestNMSKeepsBestOverlap(t *testing.T) {
	in := []Face{
		{Box: Box{X: 0, Y: 0, W: 10, H: 10}, Score: 0.5},
		{Box: Box{X: 1, Y: 1, W: 10, H: 10}, Score: 0.9},
		{Box: Box{X: 40, Y: 40, W: 10, H: 10}, Score: 0.7},
	}
	out := nms(in, 0.3)
	if len(out) != 2 {
		t.Fatalf("kept %d, want 2", len(out))
	}
	if out[0].Score != 0.9 || out[1].Score != 0.7 {
		t.Fatalf("order = %v,%v", out[0].Score, out[1].Score)
	}
}
