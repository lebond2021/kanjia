package runtime

import (
	"context"
	"testing"
)

func TestGrowPersonAddsASecondAngle(t *testing.T) {
	rt, st, _, _ := archiveTestRuntime(t, false, 0)
	ctx := context.Background()
	person, err := st.CreatePerson(ctx, "grandma", "")
	if err != nil {
		t.Fatalf("create person: %v", err)
	}
	if _, err := st.AddFace(ctx, person.ID, basis(512, 0), "", "enrol"); err != nil {
		t.Fatalf("add face: %v", err)
	}

	rt.growPerson(ctx, person.ID, basis(512, 1), "", 0.6, 0.8)

	faces, err := st.ListFaces(ctx, person.ID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(faces) != 2 {
		t.Fatalf("want two samples, got %d", len(faces))
	}
	autos := 0
	for _, f := range faces {
		if f.Source == "auto" {
			autos++
		}
	}
	if autos != 1 {
		t.Fatalf("want exactly one auto sample, got %d (rows: %+v)", autos, faces)
	}
}

func TestGrowPersonSkipsWhatIsAlreadyThere(t *testing.T) {
	rt, st, _, _ := archiveTestRuntime(t, false, 0)
	ctx := context.Background()
	person, _ := st.CreatePerson(ctx, "grandma", "")
	if _, err := st.AddFace(ctx, person.ID, basis(512, 0), "", "enrol"); err != nil {
		t.Fatalf("add face: %v", err)
	}

	rt.growPerson(ctx, person.ID, basis(512, 0), "", 0.9, 0.9)  // identical
	rt.growPerson(ctx, person.ID, basis(512, 1), "", 0.9, 0.3)  // too blurry
	rt.growPerson(ctx, person.ID, basis(512, 1), "", 0.45, 0.9) // too weak a match

	faces, _ := st.ListFaces(ctx, person.ID)
	if len(faces) != 1 {
		t.Fatalf("nothing should have been added, got %d samples", len(faces))
	}
}

func TestGrowPersonStopsAtTheCap(t *testing.T) {
	rt, st, _, _ := archiveTestRuntime(t, false, 0)
	ctx := context.Background()
	person, _ := st.CreatePerson(ctx, "grandma", "")
	for i := 0; i < maxVectorsPerHuman; i++ {
		if _, err := st.AddFace(ctx, person.ID, basis(512, i), "", "enrol"); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}
	rt.growPerson(ctx, person.ID, basis(512, maxVectorsPerHuman), "", 0.9, 0.9)
	faces, _ := st.ListFaces(ctx, person.ID)
	if len(faces) != maxVectorsPerHuman {
		t.Fatalf("cap should hold, got %d", len(faces))
	}
}
