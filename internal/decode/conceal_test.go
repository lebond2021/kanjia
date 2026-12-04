package decode

import (
	"testing"
)

// concealment builds a frame the way a decoder does when its references are
// missing: flat mid-grey content inside black letterbox padding.
func concealment(w, h int, contentRatio float64) []byte {
	rgb := make([]byte, w*h*3)
	band := int(float64(h) * (1 - contentRatio) / 2)
	for y := band; y < h-band; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 3
			rgb[i], rgb[i+1], rgb[i+2] = 128, 128, 128
		}
	}
	return rgb
}

func TestConcealmentFramesAreDetected(t *testing.T) {
	cases := []struct {
		name  string
		frame []byte
		want  bool
	}{
		{"flat grey inside letterbox", concealment(64, 64, 0.5625), true},
		{"fully grey", concealment(64, 64, 1), true},
		{"mostly grey with a decoded sliver", concealment(64, 64, 0.5625), true},
	}
	for _, c := range cases {
		if got := IsConcealment(c.frame); got != c.want {
			t.Fatalf("%s: got %v want %v", c.name, got, c.want)
		}
	}

	// A sliver of decoded picture must not save a frame that is otherwise grey:
	// paint a 6x6 block of colour into the grey area.
	withSliver := concealment(64, 64, 0.5625)
	for y := 20; y < 26; y++ {
		for x := 20; x < 26; x++ {
			i := (y*64 + x) * 3
			withSliver[i], withSliver[i+1], withSliver[i+2] = 200, 30, 40
		}
	}
	if !IsConcealment(withSliver) {
		t.Fatal("a small decoded block should still count as concealment")
	}
}

func TestRealFramesSurvive(t *testing.T) {
	// Night footage: dark but noisy, never exactly 128.
	night := make([]byte, 64*64*3)
	for i := 0; i < len(night); i += 3 {
		v := byte(20 + (i/3)%17)
		night[i], night[i+1], night[i+2] = v, v, v+1
	}
	if IsConcealment(night) {
		t.Fatal("dark noisy frame flagged as concealment")
	}

	// A bright wall fills the frame but carries texture.
	wall := make([]byte, 64*64*3)
	for i := 0; i < len(wall); i += 3 {
		v := byte(126 + (i/3)%5)
		wall[i], wall[i+1], wall[i+2] = v, v, v
	}
	if IsConcealment(wall) {
		t.Fatal("textured wall flagged as concealment")
	}

	if IsConcealment(nil) || IsConcealment(make([]byte, 8)) {
		t.Fatal("short buffers must not be flagged")
	}
}

func TestDroppedCounterStartsAtZero(t *testing.T) {
	e := New(Options{})
	if e.Dropped() != 0 {
		t.Fatalf("fresh extractor reports %d dropped", e.Dropped())
	}
	e.blank.Add(3)
	if e.Dropped() != 3 {
		t.Fatalf("counter not wired: %d", e.Dropped())
	}
}

