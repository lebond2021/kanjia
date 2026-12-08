package runtime

import (
	"testing"

	"kanjia/internal/ai"
	"kanjia/internal/decode"
	"kanjia/internal/face"
)

// A face must belong to a person the detector actually saw. On this camera the
// picker filled up with a wall clock (44×52 px, score 0.74) and with people
// printed on a TV screen, neither of which is a person in the room.
func TestInsidePersonNeedsAPersonBox(t *testing.T) {
	persons := []face.Box{{X: 100, Y: 200, W: 300, H: 400}}
	faceBox := face.Box{X: 180, Y: 220, W: 50, H: 60}
	if !insidePerson(faceBox, persons, 960) {
		t.Fatal("a face inside the person box must pass")
	}
	clock := face.Box{X: 560, Y: 250, W: 44, H: 52}
	if insidePerson(clock, persons, 960) {
		t.Fatal("a face outside every person box must be rejected")
	}
	// A figure printed on the TV: the box is a "person" to YOLO but far too
	// narrow to be somebody standing in the room.
	tv := []face.Box{{X: 700, Y: 320, W: 40, H: 90}}
	if insidePerson(face.Box{X: 705, Y: 330, W: 30, H: 34}, tv, 960) {
		t.Fatal("a 40 px wide person box is a screen, not a person")
	}
}

// Detections are normalised to the whole decoded frame, bars included; the
// picture sits in the middle band, so a box at y=0.25 of a frame with 25% bars
// starts at the top of the picture, not 25% into it.
func TestPersonPixelsMapsBarsToThePicture(t *testing.T) {
	f := frameWithBars(96, 96, 24)
	dets := []ai.Detection{{Class: 0, Label: "person", Score: 0.6,
		Box: ai.Box{X: 0.25, Y: 0.25, W: 0.5, H: 0.5}}}
	got := personPixels(dets, f)
	if len(got) != 1 {
		t.Fatalf("want 1 person box, got %d", len(got))
	}
	// Content is 96×48 starting at y=24. The box covers the full height of the
	// picture: y 24..72, x 24..72.
	if got[0].X < 23 || got[0].X > 25 || got[0].Y < 23 || got[0].Y > 25 {
		t.Fatalf("unexpected box: %+v", got[0])
	}
	if got[0].W < 47 || got[0].W > 49 || got[0].H < 47 || got[0].H > 49 {
		t.Fatalf("unexpected size: %+v", got[0])
	}
}

func TestFaceLumaSeparatesNightFromDay(t *testing.T) {
	f := frameWithBars(96, 96, 24)
	dark := face.Box{X: 10, Y: 5, W: 20, H: 10}
	if l := faceLuma(f.RGB, f.W, f.H, dark); l > 10 {
		t.Fatalf("letterbox area should be black, got %.1f", l)
	}
	if l := faceLuma(f.RGB, f.W, f.H, face.Box{X: 40, Y: 40, W: 20, H: 20}); l < 60 {
		t.Fatalf("content area should be bright, got %.1f", l)
	}
}

func TestKeepFaceCombinesEveryGate(t *testing.T) {
	f := frameWithBars(96, 96, 24)
	persons := []face.Box{{X: 20, Y: 30, W: 60, H: 50}}
	ok := face.Candidate{Face: face.Face{Score: 0.8, Box: face.Box{X: 30, Y: 35, W: 26, H: 30}}}
	if !keepFace(ok, persons, f, candidateMinSidePx) {
		t.Fatal("a bright, person-attached face must pass")
	}
	// A face in the corner while the only person stands at the other end of
	// the room: that is the wall clock, not a person.
	across := face.Candidate{Face: face.Face{Score: 0.9, Box: face.Box{X: 2, Y: 2, W: 30, H: 30}}}
	farPersons := []face.Box{{X: 60, Y: 60, W: 30, H: 30}}
	if keepFace(across, farPersons, f, candidateMinSidePx) {
		t.Fatal("a face across the room from every person must be rejected")
	}
	// No person boxes at all is "no opinion": the detector runs on a
	// downscaled frame and misses people, so the face gates decide.
	lonely := face.Candidate{Face: face.Face{Score: 0.9, Box: face.Box{X: 30, Y: 35, W: 26, H: 30}}}
	if !keepFace(lonely, nil, f, candidateMinSidePx) {
		t.Fatal("an empty person list must not reject on its own")
	}
	dark := face.Candidate{Face: face.Face{Score: 0.9, Box: face.Box{X: 30, Y: 5, W: 26, H: 18}}}
	if keepFace(dark, persons, f, candidateMinSidePx) {
		t.Fatal("a face in the black bar must be rejected")
	}
}

// frameWithBars builds a 96-wide frame whose content area is bright grey and
// whose top and bottom bars are pure black.
func frameWithBars(w, h, bar int) decode.Frame {
	rgb := make([]byte, w*h*3)
	for y := bar; y < h-bar; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 3
			rgb[i], rgb[i+1], rgb[i+2] = 120, 120, 120
		}
	}
	return decode.Frame{RGB: rgb, W: w, H: h}
}
