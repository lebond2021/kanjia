package runtime

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kanjia/internal/config"
	"kanjia/internal/store"
)

func alertTestRuntime(t *testing.T) (*Runtime, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "alerts.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := config.Default()
	cfg.Storage.RecordingsDir = t.TempDir()
	rt := &Runtime{
		cfg: cfg,
		st:  st,
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	return rt, st
}

// TestCheckAlertsWaitsForTheGracePeriod is the whole point of alertWatch: a
// camera that blips for twenty seconds must not page anyone, and the same
// camera that stays down for a minute must.
func TestCheckAlertsWaitsForTheGracePeriod(t *testing.T) {
	rt, st := alertTestRuntime(t)
	ctx := context.Background()
	if err := st.PutCamera(ctx, store.Camera{ID: "cam1", Name: "院子", Enabled: true, Host: "192.168.50.9"}); err != nil {
		t.Fatalf("put camera: %v", err)
	}

	start := time.Now()
	if err := rt.checkAlerts(ctx, start); err != nil {
		t.Fatalf("first check: %v", err)
	}
	if open, err := st.ListAlerts(ctx, store.AlertFilter{Open: true}); err != nil || len(open) != 0 {
		t.Fatalf("alert raised before the grace period: %d %v", len(open), err)
	}

	// Still down after the grace period: this one is real.
	if err := rt.checkAlerts(ctx, start.Add(alertOfflineGrace+time.Second)); err != nil {
		t.Fatalf("second check: %v", err)
	}
	open, err := st.ListAlerts(ctx, store.AlertFilter{Open: true})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(open) != 1 || open[0].Kind != AlertCameraOffline || open[0].Subject != "cam1" {
		t.Fatalf("want one camera_offline alert, got %+v", open)
	}
	if !strings.Contains(open[0].Detail, "没有连上") {
		t.Fatalf("detail should say the camera never connected: %q", open[0].Detail)
	}

	// It comes back: the alert resolves and stops showing up as open.
	rt.mu.Lock()
	rt.camStatus = map[string]int{"cam1": 4}
	rt.mu.Unlock()
	if err := rt.checkAlerts(ctx, start.Add(2*alertOfflineGrace)); err != nil {
		t.Fatalf("third check: %v", err)
	}
	if open, err := st.ListAlerts(ctx, store.AlertFilter{Open: true}); err != nil || len(open) != 0 {
		t.Fatalf("alert did not resolve: %d %v", len(open), err)
	}
}

// TestCheckAlertsReportsRecordingGaps makes sure a lens that records but stops
// writing is flagged, and that switching recording off silences it.
func TestCheckAlertsReportsRecordingGaps(t *testing.T) {
	rt, st := alertTestRuntime(t)
	ctx := context.Background()
	if err := st.PutCamera(ctx, store.Camera{ID: "cam1", Name: "院子", Enabled: true}); err != nil {
		t.Fatalf("put camera: %v", err)
	}
	lens := store.Lens{ID: "cam1#1", CameraID: "cam1", Channel: 1, Name: "镜头1", Record: true, Detect: true, Enabled: true}
	if err := st.PutLens(ctx, lens); err != nil {
		t.Fatalf("put lens: %v", err)
	}

	now := time.Now()
	rt.mu.Lock()
	rt.camStatus = map[string]int{"cam1": 4}
	rt.mu.Unlock()

	// No segments at all yet: a freshly added lens is not a gap.
	if err := rt.checkAlerts(ctx, now); err != nil {
		t.Fatalf("check: %v", err)
	}
	if open, _ := st.ListAlerts(ctx, store.AlertFilter{Open: true}); len(open) != 0 {
		t.Fatalf("alerted before any recording existed: %+v", open)
	}

	// One segment that ended an hour ago while the camera is online.
	if _, err := st.InsertSegment(ctx, store.Segment{
		LensID: lens.ID, Path: "/tmp/a.mp4",
		StartMS: now.Add(-time.Hour).UnixMilli(), EndMS: now.Add(-50 * time.Minute).UnixMilli(),
	}); err != nil {
		t.Fatalf("insert segment: %v", err)
	}
	if err := rt.checkAlerts(ctx, now); err != nil {
		t.Fatalf("check: %v", err)
	}
	open, err := st.ListAlerts(ctx, store.AlertFilter{Open: true})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(open) != 1 || open[0].Kind != AlertRecordGap || open[0].Subject != lens.ID {
		t.Fatalf("want one record_gap alert, got %+v", open)
	}

	// Turning recording off is a deliberate choice, not an incident.
	off := false
	if err := st.SetLensFlags(ctx, lens.ID, &off, nil); err != nil {
		t.Fatalf("set flags: %v", err)
	}
	if err := rt.checkAlerts(ctx, now.Add(time.Minute)); err != nil {
		t.Fatalf("check: %v", err)
	}
	if open, _ := st.ListAlerts(ctx, store.AlertFilter{Open: true}); len(open) != 0 {
		t.Fatalf("gap alert survived record=false: %+v", open)
	}
}

func TestAlertKindLabel(t *testing.T) {
	for _, kind := range []string{AlertCameraOffline, AlertDiskLow, AlertRecordGap} {
		if got := AlertKindLabel(kind); got == "" || got == kind {
			t.Fatalf("no label for %q", kind)
		}
	}
	if got := AlertKindLabel("unknown"); got != "unknown" {
		t.Fatalf("unknown kind should pass through, got %q", got)
	}
}

// TestCheckAlertsNamesTheMissingLanAddress covers the camera that sits on
// another network: the cloud has no LAN address for it, so no session can ever
// start. The alert must say that, not "offline".
func TestCheckAlertsNamesTheMissingLanAddress(t *testing.T) {
	rt, st := alertTestRuntime(t)
	ctx := context.Background()
	if err := st.PutCamera(ctx, store.Camera{ID: "cam2", Name: "远方的相机", Enabled: true}); err != nil {
		t.Fatalf("put camera: %v", err)
	}

	start := time.Now()
	if err := rt.checkAlerts(ctx, start); err != nil {
		t.Fatalf("first check: %v", err)
	}
	if err := rt.checkAlerts(ctx, start.Add(alertOfflineGrace+time.Second)); err != nil {
		t.Fatalf("second check: %v", err)
	}
	open, err := st.ListAlerts(ctx, store.AlertFilter{Open: true})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(open) != 1 {
		t.Fatalf("want one alert, got %+v", open)
	}
	if !strings.Contains(open[0].Detail, "没有局域网地址") {
		t.Fatalf("detail should name the missing address: %q", open[0].Detail)
	}
}
