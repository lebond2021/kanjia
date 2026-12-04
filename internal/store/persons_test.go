package store

import (
	"context"
	"errors"
	"testing"
)

func TestPersonAndFaceLifecycle(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()

	p, err := st.CreatePerson(ctx, " 张三 ", "家人")
	if err != nil {
		t.Fatalf("create person: %v", err)
	}
	if p.Name != "张三" || p.FaceCount != 0 {
		t.Fatalf("unexpected person: %+v", p)
	}
	if _, err := st.CreatePerson(ctx, "   ", ""); err == nil {
		t.Fatal("expected empty name to be rejected")
	}

	vec := make([]float32, 128)
	for i := range vec {
		vec[i] = float32(i) / 128
	}
	rec, err := st.AddFace(ctx, p.ID, vec, "/tmp/a.jpg", "upload")
	if err != nil {
		t.Fatalf("add face: %v", err)
	}
	if _, err := st.AddFace(ctx, p.ID, make([]float32, 64), "", ""); err == nil {
		t.Fatal("expected 64-d vector to be rejected")
	}

	people, err := st.ListPersons(ctx)
	if err != nil || len(people) != 1 || people[0].FaceCount != 1 {
		t.Fatalf("list persons: %+v %v", people, err)
	}

	faces, err := st.ListFaces(ctx, p.ID)
	if err != nil || len(faces) != 1 || len(faces[0].Vec) != 128 {
		t.Fatalf("list faces: %+v %v", faces, err)
	}
	if faces[0].Vec[10] != vec[10] {
		t.Fatalf("vector round trip failed: %v != %v", faces[0].Vec[10], vec[10])
	}

	known, err := st.KnownFaces(ctx, "sface-128")
	if err != nil || len(known) != 1 || known[0].Name != "张三" || known[0].PersonID != p.ID {
		t.Fatalf("known faces: %+v %v", known, err)
	}

	if err := st.DeleteFace(ctx, p.ID, rec.ID); err != nil {
		t.Fatalf("delete face: %v", err)
	}
	if err := st.DeleteFace(ctx, p.ID, rec.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}

	if _, err := st.AddFace(ctx, p.ID, vec, "", ""); err != nil {
		t.Fatalf("re-add face: %v", err)
	}
	if err := st.DeletePerson(ctx, p.ID); err != nil {
		t.Fatalf("delete person: %v", err)
	}
	if _, err := st.GetPerson(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete = %v, want ErrNotFound", err)
	}
	if known, _ := st.KnownFaces(ctx, "sface-128"); len(known) != 0 {
		t.Fatalf("faces survived person delete: %+v", known)
	}
}

func TestEventFacesRoundTrip(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	rows := []EventFace{
		{EventID: 7, PersonID: 1, Name: "张三", Score: 0.81},
		{EventID: 7, PersonID: 0, Name: "", Score: 0.33},
		{EventID: 8, PersonID: 2, Name: "李四", Score: 0.66},
	}
	if err := st.ReplaceEventFaces(ctx, 7, rows[:2]); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if err := st.ReplaceEventFaces(ctx, 8, rows[2:]); err != nil {
		t.Fatalf("replace 8: %v", err)
	}
	got, err := st.EventFacesFor(ctx, []int64{7, 8, 9})
	if err != nil {
		t.Fatalf("faces for: %v", err)
	}
	if len(got[7]) != 2 || len(got[8]) != 1 || len(got[9]) != 0 {
		t.Fatalf("unexpected buckets: %+v", got)
	}
	if got[7][0].Score < got[7][1].Score {
		t.Fatalf("rows not sorted by score: %+v", got[7])
	}
	// Replacing an event clears the previous rows instead of appending.
	if err := st.ReplaceEventFaces(ctx, 7, nil); err != nil {
		t.Fatalf("clear: %v", err)
	}
	got, _ = st.EventFacesFor(ctx, []int64{7})
	if len(got[7]) != 0 {
		t.Fatalf("rows survived clear: %+v", got[7])
	}
}
