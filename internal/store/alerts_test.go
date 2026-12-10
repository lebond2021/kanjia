package store

import (
	"context"
	"testing"
)

func TestAlertFoldsRepeatedRaises(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()

	first, created, err := st.RaiseAlert(ctx, Alert{
		Kind: "camera_offline", Subject: "cam-1", Detail: "相机 客厅 已离线", LastMS: 1000,
	})
	if err != nil {
		t.Fatalf("raise: %v", err)
	}
	if !created {
		t.Fatal("first raise should report created=true")
	}
	if first.ID == 0 || first.Count != 1 || first.FirstMS != 1000 {
		t.Fatalf("unexpected alert: %+v", first)
	}

	again, created, err := st.RaiseAlert(ctx, Alert{
		Kind: "camera_offline", Subject: "cam-1", Detail: "相机 客厅 已离线 2 分钟", LastMS: 2000,
	})
	if err != nil {
		t.Fatalf("raise again: %v", err)
	}
	if created {
		t.Fatal("a second raise must fold into the open row")
	}
	if again.ID != first.ID || again.Count != 2 || again.LastMS != 2000 {
		t.Fatalf("fold lost data: %+v", again)
	}
	if again.Detail != "相机 客厅 已离线 2 分钟" {
		t.Fatalf("detail should refresh: %q", again.Detail)
	}

	open, err := st.ListAlerts(ctx, AlertFilter{Open: true})
	if err != nil || len(open) != 1 {
		t.Fatalf("open list: %v %v", open, err)
	}
	if n, err := st.CountOpenAlerts(ctx); err != nil || n != 1 {
		t.Fatalf("count: %d %v", n, err)
	}
}

func TestAlertResolveThenReopen(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()

	a, _, err := st.RaiseAlert(ctx, Alert{Kind: "disk_low", Subject: "data", LastMS: 1000})
	if err != nil {
		t.Fatalf("raise: %v", err)
	}
	closed, err := st.ResolveAlert(ctx, "disk_low", "data", 5000)
	if err != nil || !closed {
		t.Fatalf("resolve: %v %v", closed, err)
	}
	if closed, _ := st.ResolveAlert(ctx, "disk_low", "data", 6000); closed {
		t.Fatal("resolving twice must not report a second close")
	}
	if n, _ := st.CountOpenAlerts(ctx); n != 0 {
		t.Fatalf("still open: %d", n)
	}

	// The partial unique index only covers open rows, so a new incident after
	// recovery has to be a fresh row instead of a resurrected one.
	next, created, err := st.RaiseAlert(ctx, Alert{Kind: "disk_low", Subject: "data", LastMS: 7000})
	if err != nil {
		t.Fatalf("re-raise: %v", err)
	}
	if !created || next.ID == a.ID {
		t.Fatalf("re-open should create a new row: %+v created=%v", next, created)
	}

	all, err := st.ListAlerts(ctx, AlertFilter{})
	if err != nil || len(all) != 2 {
		t.Fatalf("history: %v %v", all, err)
	}
	if all[0].ID != next.ID {
		t.Fatalf("open alert should sort first: %+v", all)
	}
}

// A camera that is deleted never reports "online" again, so its open alert has
// to be closed on the delete path, with a reason. What it must not lose is the
// incident itself: first_ms and count are the history the operator still needs.
func TestResolveAlertsForSubjectKeepsHistory(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()

	mine, _, err := st.RaiseAlert(ctx, Alert{
		Kind: "camera_offline", Subject: "cam-1", Detail: "camera gone", FirstMS: 1000, LastMS: 1000,
	})
	if err != nil {
		t.Fatalf("raise: %v", err)
	}
	// Fold a few more raises so the surviving count is not trivially 1.
	for i := 2; i <= 6; i++ {
		if _, _, err := st.RaiseAlert(ctx, Alert{
			Kind: "camera_offline", Subject: "cam-1", Detail: "camera gone", LastMS: int64(i * 1000),
		}); err != nil {
			t.Fatalf("raise %d: %v", i, err)
		}
	}
	other, _, err := st.RaiseAlert(ctx, Alert{
		Kind: "camera_offline", Subject: "cam-2", Detail: "still here", LastMS: 1500,
	})
	if err != nil {
		t.Fatalf("raise other: %v", err)
	}

	n, err := st.ResolveAlertsForSubject(ctx, "camera_offline", "cam-1", 9000, "subject_deleted")
	if err != nil {
		t.Fatalf("resolve for subject: %v", err)
	}
	if n != 1 {
		t.Fatalf("closed %d rows, want 1", n)
	}

	all, err := st.ListAlerts(ctx, AlertFilter{Kind: "camera_offline"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("history must keep both rows, got %d: %+v", len(all), all)
	}
	var closed Alert
	for _, a := range all {
		if a.ID == mine.ID {
			closed = a
		}
	}
	if closed.ID == 0 {
		t.Fatalf("closed row disappeared: %+v", all)
	}
	if closed.ResolvedMS != 9000 {
		t.Errorf("resolved_ms = %d, want 9000", closed.ResolvedMS)
	}
	if closed.ResolvedNote != "subject_deleted" {
		t.Errorf("resolved_note = %q, want subject_deleted", closed.ResolvedNote)
	}
	if closed.FirstMS != 1000 || closed.Count != 6 {
		t.Errorf("history changed: first_ms=%d count=%d, want 1000/6", closed.FirstMS, closed.Count)
	}

	// The other subject's alert is a different incident and must stay open.
	open, err := st.ListAlerts(ctx, AlertFilter{Open: true})
	if err != nil {
		t.Fatalf("open list: %v", err)
	}
	if len(open) != 1 || open[0].ID != other.ID {
		t.Fatalf("open alerts after resolve: %+v", open)
	}

	// Calling twice must be a no-op: the row is already closed, and the delete
	// path may be retried by a client.
	again, err := st.ResolveAlertsForSubject(ctx, "camera_offline", "cam-1", 9900, "subject_deleted")
	if err != nil {
		t.Fatalf("second resolve: %v", err)
	}
	if again != 0 {
		t.Fatalf("second resolve closed %d rows, want 0", again)
	}
	all, err = st.ListAlerts(ctx, AlertFilter{Kind: "camera_offline"})
	if err != nil || len(all) != 2 {
		t.Fatalf("history after second resolve: %v %v", all, err)
	}
	for _, a := range all {
		if a.ID == mine.ID && (a.ResolvedMS != 9000 || a.ResolvedNote != "subject_deleted") {
			t.Fatalf("second resolve rewrote the row: %+v", a)
		}
	}
}

func TestAlertAckAndPrune(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()

	a, _, err := st.RaiseAlert(ctx, Alert{Kind: "record_gap", Subject: "lens-1", LastMS: 1000})
	if err != nil {
		t.Fatalf("raise: %v", err)
	}
	if err := st.AckAlert(ctx, a.ID, 3000); err != nil {
		t.Fatalf("ack: %v", err)
	}
	open, _ := st.ListAlerts(ctx, AlertFilter{Open: true})
	if len(open) != 1 || open[0].AckMS != 3000 {
		t.Fatalf("ack not stored: %+v", open)
	}
	if err := st.AckAlert(ctx, 99999, 3000); err == nil {
		t.Fatal("acking an unknown alert should fail")
	}

	if _, err := st.ResolveAlert(ctx, "record_gap", "lens-1", 4000); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if n, err := st.PruneAlerts(ctx, 4001); err != nil || n != 1 {
		t.Fatalf("prune: %d %v", n, err)
	}
	if all, _ := st.ListAlerts(ctx, AlertFilter{}); len(all) != 0 {
		t.Fatalf("prune left rows: %+v", all)
	}
}
