package runtime

import (
	"context"
	"testing"
	"time"

	"kanjia/internal/recorder"
	"kanjia/internal/store"
)

// gapLensFixture builds a camera with one recording lens and one segment that
// closed an hour ago, which is what the index alone would call a gap.
func gapLensFixture(t *testing.T, rt *Runtime, st *store.Store) (store.Lens, time.Time) {
	t.Helper()
	ctx := context.Background()
	if err := st.PutCamera(ctx, store.Camera{ID: "cam1", Name: "yard", Enabled: true}); err != nil {
		t.Fatalf("put camera: %v", err)
	}
	lens := store.Lens{ID: "cam1#1", CameraID: "cam1", Channel: 1, Name: "lens1", Record: true, Detect: true, Enabled: true}
	if err := st.PutLens(ctx, lens); err != nil {
		t.Fatalf("put lens: %v", err)
	}
	now := time.Now()
	if _, err := st.InsertSegment(ctx, store.Segment{
		LensID: lens.ID, Path: "/tmp/a.mp4",
		StartMS: now.Add(-time.Hour).UnixMilli(), EndMS: now.Add(-50 * time.Minute).UnixMilli(),
	}); err != nil {
		t.Fatalf("insert segment: %v", err)
	}
	rt.mu.Lock()
	rt.camStatus = map[string]int{"cam1": 4}
	rt.mu.Unlock()
	return lens, now
}

// TestOpenSegmentWriteSuppressesTheGapAlert is the defect KJ-R07-009 was a
// symptom of: a five-minute segment only reaches the index when it closes, so
// the index said "last segment ended an hour ago" while the recorder was
// happily writing. The recorder's own last write settles it.
func TestOpenSegmentWriteSuppressesTheGapAlert(t *testing.T) {
	rt, st := alertTestRuntime(t)
	ctx := context.Background()
	lens, now := gapLensFixture(t, rt, st)

	fresh := now.UnixMilli() - 5_000
	rt.recStatsOverride = func() []recorder.RecorderStats {
		return []recorder.RecorderStats{{Lens: lens.ID, Open: true, LastWriteMS: fresh}}
	}
	if err := rt.checkAlerts(ctx, now); err != nil {
		t.Fatalf("check: %v", err)
	}
	if open, _ := st.ListAlerts(ctx, store.AlertFilter{Open: true}); len(open) != 0 {
		t.Fatalf("alerted while frames were still going into the open segment: %+v", open)
	}

	// Same lens, but nothing has reached the file for ten minutes: that is a
	// stall, and it has to be reported even though a segment is still open.
	stale := now.UnixMilli() - 10*60_000
	rt.recStatsOverride = func() []recorder.RecorderStats {
		return []recorder.RecorderStats{{Lens: lens.ID, Open: true, LastWriteMS: stale}}
	}
	if err := rt.checkAlerts(ctx, now.Add(time.Second)); err != nil {
		t.Fatalf("check: %v", err)
	}
	open, err := st.ListAlerts(ctx, store.AlertFilter{Open: true})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(open) != 1 || open[0].Kind != AlertRecordGap || open[0].Subject != lens.ID {
		t.Fatalf("want one record_gap alert for a stalled writer, got %+v", open)
	}
}

// TestRecordGapRecoveryNeedsTwoHealthyTicks keeps a flapping status from
// closing and reopening the same alert every minute. That is how one incident
// produced twenty rows quoting a timestamp from before it started.
func TestRecordGapRecoveryNeedsTwoHealthyTicks(t *testing.T) {
	rt, st := alertTestRuntime(t)
	ctx := context.Background()
	lens, now := gapLensFixture(t, rt, st)

	rt.recStatsOverride = func() []recorder.RecorderStats {
		return []recorder.RecorderStats{{Lens: lens.ID, Open: true, LastWriteMS: now.UnixMilli() - 20*60_000}}
	}
	if err := rt.checkAlerts(ctx, now); err != nil {
		t.Fatalf("check: %v", err)
	}
	if open, _ := st.ListAlerts(ctx, store.AlertFilter{Open: true}); len(open) != 1 {
		t.Fatalf("want the gap alert raised, got %+v", open)
	}

	// Writing again: one healthy tick is not enough to call it recovered.
	// The stamps come from the same clock checkAlerts is given: mixing
	// time.Now() with a fake now would make the write look older than it is.
	first := now.Add(alertTick)
	rt.recStatsOverride = func() []recorder.RecorderStats {
		return []recorder.RecorderStats{{Lens: lens.ID, Open: true, LastWriteMS: first.UnixMilli(), LastVideoMS: first.UnixMilli()}}
	}
	if err := rt.checkAlerts(ctx, first); err != nil {
		t.Fatalf("check: %v", err)
	}
	if open, _ := st.ListAlerts(ctx, store.AlertFilter{Open: true}); len(open) != 1 {
		t.Fatalf("resolved after a single healthy tick: %+v", open)
	}
	// Two ticks of continuous health: now it may close.
	second := now.Add(3 * alertTick)
	rt.recStatsOverride = func() []recorder.RecorderStats {
		return []recorder.RecorderStats{{Lens: lens.ID, Open: true, LastWriteMS: second.UnixMilli(), LastVideoMS: second.UnixMilli()}}
	}
	if err := rt.checkAlerts(ctx, second); err != nil {
		t.Fatalf("check: %v", err)
	}
	if open, _ := st.ListAlerts(ctx, store.AlertFilter{Open: true}); len(open) != 0 {
		t.Fatalf("alert did not resolve after sustained recovery: %+v", open)
	}
}

// TestStaleSegmentEndIsIgnored pins the guard itself: a read that comes back
// older than a value already handled must not be believed.
func TestStaleSegmentEndIsIgnored(t *testing.T) {
	rt, _ := alertTestRuntime(t)
	now := time.Now().UnixMilli()
	newest := now - 60_000

	if got := rt.settleSegmentEnd("cam1#1", newest, now); got != newest {
		t.Fatalf("first read should be accepted: got %d want %d", got, newest)
	}
	stale := now - 24*60_000
	if got := rt.settleSegmentEnd("cam1#1", stale, now); got != newest {
		t.Fatalf("stale read was believed: got %d want %d", got, newest)
	}
	// A legitimately newer value still wins, and a small step backwards that is
	// itself recent is not worth arguing about.
	if got := rt.settleSegmentEnd("cam1#1", now-1_000, now); got != now-1_000 {
		t.Fatalf("recent value should be accepted: got %d", got)
	}
}

// TestLensWithoutRecordingNeverPages makes sure the deliberate "record off"
// choice is silent even while the recorder reports nothing.
func TestLensWithoutRecordingNeverPages(t *testing.T) {
	rt, st := alertTestRuntime(t)
	ctx := context.Background()
	lens, now := gapLensFixture(t, rt, st)
	off := false
	if err := st.SetLensFlags(ctx, lens.ID, &off, nil); err != nil {
		t.Fatalf("set flags: %v", err)
	}
	if err := rt.checkAlerts(ctx, now); err != nil {
		t.Fatalf("check: %v", err)
	}
	if open, _ := st.ListAlerts(ctx, store.AlertFilter{Open: true}); len(open) != 0 {
		t.Fatalf("paged for a lens with recording switched off: %+v", open)
	}
}
