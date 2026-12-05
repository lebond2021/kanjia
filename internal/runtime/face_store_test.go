package runtime

import (
	"context"
	"strconv"
	"testing"
	"time"

	"kanjia/internal/face"
	"kanjia/internal/store"
)

func faceCandidateFor(st *store.Store, lens string, eventID int64, vec []float32, score, quality float64) store.FaceCandidate {
	return store.FaceCandidate{
		EventID: eventID, LensID: lens,
		ThumbPath: "/tmp/e" + strconv.FormatInt(eventID, 10) + ".jpg",
		Vec:       face.EncodeVec(vec),
		Score:     score, Quality: quality, State: face.StateUnknown,
	}
}

func TestStoreCandidateMergesRepeatSighting(t *testing.T) {
	rt, st, _, _ := archiveTestRuntime(t, false, 0)
	ctx := context.Background()
	at := time.Now()
	vec := basis(512, 0)

	merged, err := rt.storeCandidate(ctx, faceCandidateFor(st, "cam#1", 1, vec, 0.8, 0.6), vec, at)
	if err != nil || merged {
		t.Fatalf("first sighting should insert: merged=%v err=%v", merged, err)
	}
	// Same face, 90 seconds later, slightly noisier: one row, seen twice.
	second := faceCandidateFor(st, "cam#1", 2, vec, 0.7, 0.5)
	merged, err = rt.storeCandidate(ctx, second, vec, at.Add(90*time.Second))
	if err != nil || !merged {
		t.Fatalf("repeat should merge: merged=%v err=%v", merged, err)
	}
	rows, err := st.ListFaceCandidates(ctx, 10, false)
	if err != nil || len(rows) != 1 {
		t.Fatalf("want one row, got %d (%v)", len(rows), err)
	}
	if rows[0].Seen != 2 {
		t.Fatalf("seen should be 2, got %d", rows[0].Seen)
	}
	if rows[0].Score != 0.8 || rows[0].Quality != 0.6 {
		t.Fatalf("merge should keep the better score/quality: %+v", rows[0])
	}
}

func TestStoreCandidateKeepsDifferentPeopleApart(t *testing.T) {
	rt, st, _, _ := archiveTestRuntime(t, false, 0)
	ctx := context.Background()
	at := time.Now()
	a := basis(512, 0)
	b := basis(512, 1)

	if _, err := rt.storeCandidate(ctx, faceCandidateFor(st, "cam#1", 1, a, 0.8, 0.6), a, at); err != nil {
		t.Fatalf("first: %v", err)
	}
	merged, err := rt.storeCandidate(ctx, faceCandidateFor(st, "cam#1", 2, b, 0.8, 0.6), b, at.Add(time.Minute))
	if err != nil || merged {
		t.Fatalf("different face must insert: merged=%v err=%v", merged, err)
	}
	rows, _ := st.ListFaceCandidates(ctx, 10, false)
	if len(rows) != 2 {
		t.Fatalf("want two rows, got %d", len(rows))
	}
}

func TestStoreCandidateMergesAcrossTheMeasuredGap(t *testing.T) {
	rt, st, _, _ := archiveTestRuntime(t, false, 0)
	ctx := context.Background()
	at := time.Now()
	a := basis(512, 0)
	b := basis(512, 1)
	// cos(a, b) = 0.40: the top of the same-person range, the bottom of nothing.
	mix := make([]float32, 512)
	for i := range mix {
		mix[i] = 0.4*b[i] + 0.9165*a[i]
	}
	if _, err := rt.storeCandidate(ctx, faceCandidateFor(st, "cam#1", 1, a, 0.8, 0.6), a, at); err != nil {
		t.Fatalf("first: %v", err)
	}
	merged, err := rt.storeCandidate(ctx, faceCandidateFor(st, "cam#1", 2, mix, 0.8, 0.6), mix, at.Add(30*time.Second))
	if err != nil || !merged {
		t.Fatalf("a 0.40 match inside the window is the same visit: merged=%v err=%v", merged, err)
	}
}

func TestStoreCandidateOutsideWindowInserts(t *testing.T) {
	rt, st, _, _ := archiveTestRuntime(t, false, 0)
	ctx := context.Background()
	at := time.Now()
	vec := basis(512, 0)
	if _, err := rt.storeCandidate(ctx, faceCandidateFor(st, "cam#1", 1, vec, 0.8, 0.6), vec, at); err != nil {
		t.Fatalf("first: %v", err)
	}
	merged, err := rt.storeCandidate(ctx, faceCandidateFor(st, "cam#1", 2, vec, 0.8, 0.6), vec, at.Add(10*time.Minute))
	if err != nil || merged {
		t.Fatalf("a sighting ten minutes later is a new visit: merged=%v err=%v", merged, err)
	}
}

// basis is the unit vector along one axis: two different axes are orthogonal,
// which is the cleanest stand-in for "two different people".
func basis(dim, pos int) []float32 {
	v := make([]float32, dim)
	v[pos%dim] = 1
	return v
}
