package store

import (
	"context"
	"errors"
	"testing"

	"kanjia/internal/face"
)

func candidateVec(seed float32) []byte {
	v := make([]float32, 128)
	for i := range v {
		v[i] = seed
	}
	return face.EncodeVec(v)
}

func TestFaceCandidateLifecycle(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()

	id, err := st.InsertFaceCandidate(ctx, FaceCandidate{
		EventID: 7, LensID: "cam#1", ThumbPath: "/tmp/e7-0.jpg",
		Vec: candidateVec(0.5), Score: 0.91,
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}

	// Unknown scope must include it; matching a person must hide it from that
	// scope but keep it under "all".
	unknown, err := st.ListFaceCandidates(ctx, 10, true)
	if err != nil || len(unknown) != 1 {
		t.Fatalf("list unknown: %v %v", unknown, err)
	}
	if err := st.MarkFaceCandidatePerson(ctx, id, 3, "张三"); err != nil {
		t.Fatalf("mark: %v", err)
	}
	unknown, _ = st.ListFaceCandidates(ctx, 10, true)
	if len(unknown) != 0 {
		t.Fatalf("named candidate should leave the unknown list: %v", unknown)
	}
	all, err := st.ListFaceCandidates(ctx, 10, false)
	if err != nil || len(all) != 1 || all[0].Name != "张三" || all[0].PersonID != 3 {
		t.Fatalf("list all: %+v %v", all, err)
	}

	got, err := st.GetFaceCandidate(ctx, id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	vec, err := got.CandidateVector()
	if err != nil || len(vec) != 128 || vec[0] != 0.5 {
		t.Fatalf("vector round trip: %v %v", len(vec), err)
	}

	if err := st.DeleteFaceCandidate(ctx, id); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := st.GetFaceCandidate(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if err := st.DeleteFaceCandidate(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete should be ErrNotFound, got %v", err)
	}
}

func TestPruneFaceCandidatesKeepsNewest(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		if _, err := st.InsertFaceCandidate(ctx, FaceCandidate{
			EventID: int64(i + 1), Vec: candidateVec(float32(i)),
		}); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}
	n, err := st.PruneFaceCandidates(ctx, 2)
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if n != 3 {
		t.Fatalf("want 3 removed, got %d", n)
	}
	left, _ := st.ListFaceCandidates(ctx, 10, false)
	if len(left) != 2 || left[0].EventID != 5 || left[1].EventID != 4 {
		t.Fatalf("unexpected survivors: %+v", left)
	}
	if total, _ := st.CountFaceCandidates(ctx); total != 2 {
		t.Fatalf("count: %d", total)
	}
}

func TestFaceCandidateRejectsEmptyVector(t *testing.T) {
	st := openTemp(t)
	if _, err := st.InsertFaceCandidate(context.Background(), FaceCandidate{EventID: 1}); err == nil {
		t.Fatal("expected an error for a missing vector")
	}
}

// A long event is recognised again on every detection burst. Each burst wrote
// the same crop file, so the picker showed the same face six times.
func TestFaceCandidateIgnoresRepeatedCrop(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()

	c := FaceCandidate{EventID: 9, LensID: "cam#1", ThumbPath: "/tmp/e9-0.jpg",
		Vec: candidateVec(0.4), Score: 0.83}
	if _, err := st.InsertFaceCandidate(ctx, c); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if _, err := st.InsertFaceCandidate(ctx, c); err != nil {
		t.Fatalf("second insert must not fail: %v", err)
	}
	n, err := st.CountFaceCandidates(ctx)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Fatalf("want 1 candidate, got %d", n)
	}

	// A different crop of the same event is still a separate face — and a
	// different crop means a different frame, hence a different vector. Two rows
	// with the same vector are the same picture stored twice, which the identity
	// index on (event_id, vec_hash) refuses.
	c.ThumbPath = "/tmp/e9-1.jpg"
	c.Vec = candidateVec(0.6)
	if _, err := st.InsertFaceCandidate(ctx, c); err != nil {
		t.Fatalf("third insert: %v", err)
	}
	if n, _ := st.CountFaceCandidates(ctx); n != 2 {
		t.Fatalf("want 2 candidates, got %d", n)
	}
}
