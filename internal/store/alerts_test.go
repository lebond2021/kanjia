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
