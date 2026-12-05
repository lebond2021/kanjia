package face

import "testing"

// Night vision produces a grey frame, and an ArcFace vector from a grey face is
// not comparable with daylight samples. Night is decided by chroma, not by
// brightness: a dim colour scene still has colour, IR does not.
func TestNightComesFromChroma(t *testing.T) {
	w, h := 96, 96
	box := Box{X: 8, Y: 8, W: 80, H: 80}
	f := Face{Box: box, Landmarks: frontal(48, 48)}

	grey := make([]byte, w*h*3)
	for i := range grey {
		grey[i] = 96
	}
	night := Score(grey, w, h, f)
	if !night.Night {
		t.Fatalf("grey face at luma 96 should read as night, saturation %0.3f", night.Saturation)
	}

	colour := make([]byte, w*h*3)
	for i := 0; i < w*h; i++ {
		colour[i*3], colour[i*3+1], colour[i*3+2] = 150, 110, 90
	}
	day := Score(colour, w, h, f)
	if day.Night {
		t.Fatalf("warm colour face should not read as night, saturation %0.3f", day.Saturation)
	}
	if day.Saturation <= night.Saturation {
		t.Fatalf("colour saturation %0.3f should beat grey %0.3f", day.Saturation, night.Saturation)
	}

	// A nearly black frame is not night vision either: there is nothing to see.
	black := make([]byte, w*h*3)
	dead := Score(black, w, h, f)
	if dead.Night {
		t.Fatalf("an unlit frame should not be classified as night")
	}
}
