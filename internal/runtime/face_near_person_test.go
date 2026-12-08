package runtime

import (
	"testing"

	"kanjia/internal/face"
)

// The face has to belong to a body: either it sits on top of the person box, or
// its head pokes out above it (bowed head, someone sitting down).
func TestFaceNearPersonAcceptsOverlapAndAHeadAbove(t *testing.T) {
	persons := []face.Box{{X: 100, Y: 200, W: 200, H: 400}}
	inside := face.Box{X: 160, Y: 230, W: 80, H: 90}
	if !faceNearPerson(inside, persons, 960, 0.3) {
		t.Fatal("a face inside the person box must pass")
	}
	above := face.Box{X: 180, Y: 150, W: 60, H: 70}
	if !faceNearPerson(above, persons, 960, 0.3) {
		t.Fatal("a head just above the person box must pass")
	}
}

// A face beside the body is a different person, or a face-shaped thing on the
// wall — it must not be attributed to that box.
func TestFaceNearPersonRejectsAFaceBesideTheBody(t *testing.T) {
	persons := []face.Box{{X: 100, Y: 200, W: 200, H: 400}}
	beside := face.Box{X: 20, Y: 250, W: 60, H: 70}
	if faceNearPerson(beside, persons, 960, 0.3) {
		t.Fatal("a face to the left of the box must be rejected")
	}
	// Far below the box, still lined up horizontally: nobody stands there.
	farBelow := face.Box{X: 180, Y: 700, W: 60, H: 70}
	if faceNearPerson(farBelow, persons, 960, 0.3) {
		t.Fatal("a face well below the box must be rejected")
	}
	// Above the box but off to the side: a picture on the wall, not a head.
	aboveAndAside := face.Box{X: 20, Y: 150, W: 60, H: 70}
	if faceNearPerson(aboveAndAside, persons, 960, 0.3) {
		t.Fatal("a face above and beside the box must be rejected")
	}
}

// A television is a narrow "person" box. It used to swallow every face in the
// room; the width floor is what keeps it out.
func TestFaceNearPersonIgnoresNarrowBoxes(t *testing.T) {
	tv := []face.Box{{X: 100, Y: 200, W: 40, H: 300}}
	faceOnTV := face.Box{X: 90, Y: 220, W: 60, H: 70}
	if faceNearPerson(faceOnTV, tv, 960, 0.3) {
		t.Fatal("a 40px wide box is not a person at 960px wide")
	}
}

func TestFaceNearPersonNeedsAPerson(t *testing.T) {
	if faceNearPerson(face.Box{X: 10, Y: 10, W: 50, H: 50}, nil, 960, 0.3) {
		t.Fatal("no person boxes means no attachment")
	}
	if faceNearPerson(face.Box{}, []face.Box{{X: 0, Y: 0, W: 300, H: 300}}, 960, 0.3) {
		t.Fatal("an empty face box attaches to nothing")
	}
}

// The overlap rule and the head-above rule are separate: a face that is mostly
// outside the box but centred over the torso still counts, one that barely
// clips the corner does not.
func TestFaceNearPersonOverlapFractionMatters(t *testing.T) {
	persons := []face.Box{{X: 100, Y: 200, W: 200, H: 400}}
	// Half the face hangs off the left edge of the box, but the centre is still
	// over the torso: accepted by the band rule.
	half := face.Box{X: 60, Y: 260, W: 80, H: 90}
	if !faceNearPerson(half, persons, 960, 0.3) {
		t.Fatal("a face centred over the torso must pass")
	}
	// A sliver of a face in the corner of the box, centred well outside it.
	sliver := face.Box{X: 20, Y: 180, W: 90, H: 100}
	if faceNearPerson(sliver, persons, 960, 0.3) {
		t.Fatal("a corner sliver must not attach")
	}
}
