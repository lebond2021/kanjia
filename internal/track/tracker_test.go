package track

import (
	"testing"
	"time"
)

func box(x, y, w, h float64) Box { return Box{X: x, Y: y, W: w, H: h} }

func TestUpdateKeepsIdentityAcrossFrames(t *testing.T) {
	tr := New()
	now := time.Unix(0, 0)
	var id int64
	for i := 0; i < 4; i++ {
		got := tr.Update([]Det{{Class: 0, Score: 0.8, Box: box(0.40+0.01*float64(i), 0.40, 0.10, 0.20)}}, now.Add(time.Duration(i)*500*time.Millisecond))
		if len(got) != 1 {
			t.Fatalf("frame %d: got %d tracks", i, len(got))
		}
		if i == 0 {
			id = got[0].ID
		} else if got[0].ID != id {
			t.Fatalf("frame %d: id changed %d -> %d", i, id, got[0].ID)
		}
	}
	if tr.tracks[0].Hits != 4 {
		t.Fatalf("hits = %d, want 4", tr.tracks[0].Hits)
	}
}

func TestFastMotionStillMatches(t *testing.T) {
	tr := New()
	now := time.Unix(0, 0)
	a := tr.Update([]Det{{Class: 0, Score: 0.7, Box: box(0.20, 0.40, 0.10, 0.20)}}, now)
	firstBox := a[0].Box
	firstID := a[0].ID
	// A third of the frame to the right, no overlap at all -- the kind of jump
	// 2 fps produces for someone walking.
	b := tr.Update([]Det{{Class: 0, Score: 0.7, Box: box(0.33, 0.40, 0.10, 0.20)}}, now.Add(500*time.Millisecond))
	if firstID != b[0].ID {
		t.Fatalf("identity lost on a fast move: %d -> %d", firstID, b[0].ID)
	}
	if IoU(firstBox, b[0].Box) != 0 {
		t.Fatal("test expects the two boxes not to overlap")
	}
}

func TestDifferentClassDoesNotMatch(t *testing.T) {
	tr := New()
	now := time.Unix(0, 0)
	a := tr.Update([]Det{{Class: 0, Score: 0.7, Box: box(0.4, 0.4, 0.1, 0.2)}}, now)
	b := tr.Update([]Det{{Class: 15, Score: 0.7, Box: box(0.4, 0.4, 0.1, 0.2)}}, now.Add(500*time.Millisecond))
	if a[0].ID == b[0].ID {
		t.Fatal("a cat must not inherit a person's identity")
	}
}

func TestMissesExpireTrack(t *testing.T) {
	tr := New()
	now := time.Unix(0, 0)
	a := tr.Update([]Det{{Class: 0, Score: 0.7, Box: box(0.4, 0.4, 0.1, 0.2)}}, now)
	for i := 0; i < 6; i++ {
		tr.Update(nil, now.Add(time.Duration(i+1)*500*time.Millisecond))
	}
	if len(tr.tracks) != 0 {
		t.Fatalf("track survived %d misses", 6)
	}
	b := tr.Update([]Det{{Class: 0, Score: 0.7, Box: box(0.4, 0.4, 0.1, 0.2)}}, now.Add(4*time.Second))
	if b[0].ID == a[0].ID {
		t.Fatal("a track that expired must not be reused")
	}
}

func TestTwoObjectsKeepTheirIDs(t *testing.T) {
	tr := New()
	now := time.Unix(0, 0)
	left := Det{Class: 0, Score: 0.8, Box: box(0.10, 0.40, 0.08, 0.18)}
	right := Det{Class: 0, Score: 0.8, Box: box(0.70, 0.40, 0.08, 0.18)}
	first := tr.Update([]Det{left, right}, now)
	// They swap order in the detection list; identity follows the box, not the index.
	second := tr.Update([]Det{right, left}, now.Add(500*time.Millisecond))
	if second[0].ID != first[1].ID || second[1].ID != first[0].ID {
		t.Fatalf("ids followed the list order: %d,%d vs %d,%d",
			first[0].ID, first[1].ID, second[0].ID, second[1].ID)
	}
}

func TestStillSeparatesFixtureFromWalker(t *testing.T) {
	tr := New()
	start := time.Unix(0, 0)
	// A fixture: the same box with sub-threshold jitter, seen for 30 s.
	for i := 0; i < 60; i++ {
		j := 0.001 * float64(i%2)
		tr.Update([]Det{{Class: 0, Score: 0.6, Box: box(0.30+j, 0.30, 0.10, 0.10)}}, start.Add(time.Duration(i)*500*time.Millisecond))
	}
	fixture := tr.tracks[0]
	if !fixture.Still(20*time.Second, start.Add(30*time.Second)) {
		t.Fatalf("fixture not recognised as still: travel=%v hits=%d", fixture.Travel, fixture.Hits)
	}

	tr2 := New()
	for i := 0; i < 10; i++ {
		tr2.Update([]Det{{Class: 0, Score: 0.8, Box: box(0.10+0.05*float64(i), 0.40, 0.10, 0.20)}}, start.Add(time.Duration(i)*500*time.Millisecond))
	}
	walker := tr2.tracks[0]
	if walker.Still(20*time.Second, start.Add(5*time.Second)) {
		t.Fatalf("walker counted as still: travel=%v", walker.Travel)
	}
}

func TestIoU(t *testing.T) {
	a := box(0, 0, 0.2, 0.2)
	if got := IoU(a, a); got < 0.999 {
		t.Fatalf("self IoU = %v", got)
	}
	if got := IoU(a, box(0.5, 0.5, 0.2, 0.2)); got != 0 {
		t.Fatalf("disjoint IoU = %v", got)
	}
	if got := IoU(a, box(0.1, 0, 0.2, 0.2)); got < 0.32 || got > 0.34 {
		t.Fatalf("half overlap IoU = %v, want ~1/3", got)
	}
}
