package runtime

import (
	"context"
	"testing"

	"kanjia/internal/store"
)

// KJ-R09-002: deleting a camera now resolves its alerts, but rows left over
// from builds before that fix stay open forever. Production carried one for a
// camera deleted days earlier, and the overview kept saying a device was
// offline. The sweep must close exactly the rows whose subject is gone, keep
// the history readable, and never touch an alert whose subject still exists.
func TestSweepClosesAlertsOfDeletedSubjects(t *testing.T) {
	rt, st := alertTestRuntime(t)
	ctx := context.Background()

	if err := st.PutCamera(ctx, store.Camera{ID: "alive", Name: "院子", Enabled: true, Host: "192.168.50.9"}); err != nil {
		t.Fatalf("put camera: %v", err)
	}
	raise := func(kind, subject string) {
		t.Helper()
		if _, _, err := st.RaiseAlert(ctx, store.Alert{Kind: kind, Subject: subject, Detail: "test"}); err != nil {
			t.Fatalf("raise %s/%s: %v", kind, subject, err)
		}
	}
	raise(AlertCameraOffline, "gone")
	raise(AlertRecordGap, "gone#1")
	raise(AlertCameraOffline, "alive")

	if err := rt.sweepOrphanAlerts(ctx); err != nil {
		t.Fatalf("sweep: %v", err)
	}

	open, err := st.ListAlerts(ctx, store.AlertFilter{Open: true})
	if err != nil {
		t.Fatalf("list open: %v", err)
	}
	if len(open) != 1 || open[0].Subject != "alive" {
		t.Fatalf("open alerts = %+v, want only the camera that still exists", open)
	}

	all, err := st.ListAlerts(ctx, store.AlertFilter{})
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	closed := 0
	for _, a := range all {
		if a.Subject == "alive" {
			continue
		}
		if a.ResolvedMS == 0 || a.ResolvedNote != "subject_deleted" {
			t.Fatalf("alert %s/%s closed as %q at %d, want subject_deleted with a time",
				a.Kind, a.Subject, a.ResolvedNote, a.ResolvedMS)
		}
		closed++
	}
	if closed != 2 {
		t.Fatalf("closed %d orphan rows, want 2 (history must stay)", closed)
	}

	// A second sweep is a no-op: nothing open points at a missing subject.
	if err := rt.sweepOrphanAlerts(ctx); err != nil {
		t.Fatalf("second sweep: %v", err)
	}
	if open, err = st.ListAlerts(ctx, store.AlertFilter{Open: true}); err != nil || len(open) != 1 {
		t.Fatalf("after the second sweep: %d open, %v", len(open), err)
	}
}
