package store

import (
	"context"
	"testing"
)

// SetEventFacePerson is what makes a just-enrolled face show up on the event it
// came from. Three shapes have to work: an unnamed row already on the event, the
// same person already named (score only goes up), and an event with no row yet.
func TestSetEventFacePerson(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()

	if err := st.ReplaceEventFaces(ctx, 7, []EventFace{
		{EventID: 7, PersonID: 0, Name: "", Score: 0.44},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// 1. An unnamed row becomes the named one, keeping the event it belongs to.
	if err := st.SetEventFacePerson(ctx, 7, 3, "奶奶", 0.71); err != nil {
		t.Fatalf("name unnamed row: %v", err)
	}
	got, err := st.EventFacesFor(ctx, []int64{7})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(got[7]) != 1 {
		t.Fatalf("expected one row, got %+v", got[7])
	}
	if got[7][0].Name != "奶奶" || got[7][0].PersonID != 3 {
		t.Fatalf("row not renamed: %+v", got[7][0])
	}

	// 2. The same person again only raises the score; a lower one is ignored.
	if err := st.SetEventFacePerson(ctx, 7, 3, "奶奶", 0.82); err != nil {
		t.Fatalf("raise: %v", err)
	}
	if err := st.SetEventFacePerson(ctx, 7, 3, "奶奶", 0.60); err != nil {
		t.Fatalf("lower: %v", err)
	}
	got, _ = st.EventFacesFor(ctx, []int64{7})
	if len(got[7]) != 1 || got[7][0].Score < 0.819 {
		t.Fatalf("score should stay at the maximum: %+v", got[7])
	}

	// 3. An event with no rows at all gets one.
	if err := st.SetEventFacePerson(ctx, 9, 4, "爸", 0.55); err != nil {
		t.Fatalf("insert: %v", err)
	}
	got, _ = st.EventFacesFor(ctx, []int64{9})
	if len(got[9]) != 1 || got[9][0].Name != "爸" {
		t.Fatalf("row not inserted: %+v", got[9])
	}
}
