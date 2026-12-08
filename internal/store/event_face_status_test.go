package store

import (
	"context"
	"testing"
)

// The event card shows one verdict per event; the status endpoint counts them.
// Both read the same column, so the round trip is worth pinning.
func TestEventFaceStatusRoundTrip(t *testing.T) {
	st := openTemp(t)
	defer st.Close()
	ctx := context.Background()

	named, err := st.InsertEvent(ctx, Event{LensID: "cam#1", Type: "person", StartMS: 1000, EndMS: 2000})
	if err != nil {
		t.Fatalf("insert named: %v", err)
	}
	small, err := st.InsertEvent(ctx, Event{LensID: "cam#1", Type: "person", StartMS: 2000, EndMS: 3000})
	if err != nil {
		t.Fatalf("insert small: %v", err)
	}
	if err := st.SetEventFaceStatus(ctx, named, "named"); err != nil {
		t.Fatalf("set named: %v", err)
	}
	if err := st.SetEventFaceStatus(ctx, small, "small"); err != nil {
		t.Fatalf("set small: %v", err)
	}
	got, err := st.GetEvent(ctx, small)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.FaceStatus != "small" {
		t.Fatalf("face_status did not survive the round trip: %q", got.FaceStatus)
	}

	counts, err := st.CountEventFaceStatus(ctx, 0)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if counts["named"] != 1 || counts["small"] != 1 {
		t.Fatalf("unexpected counts: %+v", counts)
	}

	// The window is exclusive on the start, and events without a verdict are
	// not counted at all — an empty string is "not measured", not "unknown".
	if _, err := st.InsertEvent(ctx, Event{LensID: "cam#1", Type: "motion", StartMS: 5000, EndMS: 6000}); err != nil {
		t.Fatalf("insert blank: %v", err)
	}
	counts, err = st.CountEventFaceStatus(ctx, 1500)
	if err != nil {
		t.Fatalf("count window: %v", err)
	}
	if counts["named"] != 0 || counts["small"] != 1 {
		t.Fatalf("window should drop the early event: %+v", counts)
	}
}

func TestSetEventFaceStatusIgnoresZeroID(t *testing.T) {
	st := openTemp(t)
	defer st.Close()
	if err := st.SetEventFaceStatus(context.Background(), 0, "named"); err != nil {
		t.Fatalf("a zero id is a no-op, not an error: %v", err)
	}
}
