package runtime

import (
	"context"
	"testing"

	"kanjia/internal/store"
)

// A person who lingers in frame keeps extending the same event, and a later pass
// can easily come back with no match (he turned away). The name found earlier
// must survive that: an event losing its label looks like the feature is broken.
func TestReplaceFacesKeepingNames(t *testing.T) {
	rt, st, _, _ := archiveTestRuntime(t, false, 0)
	ctx := context.Background()

	if err := st.ReplaceEventFaces(ctx, 11, []store.EventFace{
		{EventID: 11, PersonID: 5, Name: "奶奶", Score: 0.70},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// New pass found nobody: the old label stays.
	if err := rt.replaceFacesKeepingNames(ctx, 11, nil); err != nil {
		t.Fatalf("keep: %v", err)
	}
	got, err := st.EventFacesFor(ctx, []int64{11})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(got[11]) != 1 || got[11][0].Name != "奶奶" {
		t.Fatalf("name was dropped by an empty pass: %+v", got[11])
	}

	// A pass that does name someone replaces the row set.
	if err := rt.replaceFacesKeepingNames(ctx, 11, []store.EventFace{
		{EventID: 11, PersonID: 6, Name: "爸", Score: 0.66},
	}); err != nil {
		t.Fatalf("replace: %v", err)
	}
	got, _ = st.EventFacesFor(ctx, []int64{11})
	if len(got[11]) != 1 || got[11][0].Name != "爸" {
		t.Fatalf("named pass did not replace: %+v", got[11])
	}

	// An event that never had a name is simply written.
	if err := rt.replaceFacesKeepingNames(ctx, 12, []store.EventFace{
		{EventID: 12, PersonID: 6, Name: "爸", Score: 0.5},
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	got, _ = st.EventFacesFor(ctx, []int64{12})
	if len(got[12]) != 1 || got[12][0].Name != "爸" {
		t.Fatalf("first named pass not stored: %+v", got[12])
	}
}
