package runtime

import (
	"context"
	"testing"
	"time"

	"kanjia/internal/recorder"
	"kanjia/internal/store"
)

// The alert that existed before these tests could only fire on the index, so a
// stop shorter than a segment plus the fifteen-minute grace was invisible: the
// recording was gone and nothing said so. These tests pin the live bound that
// replaces it for lenses which are supposed to be writing all the time.

// liveLensFixture builds one camera with one recording lens and a segment that
// closed `ago` before now, so the index alone can be made to look healthy while
// the recorder is not writing.
func liveLensFixture(t *testing.T, rt *Runtime, st *store.Store, ago time.Duration) (store.Lens, time.Time) {
	t.Helper()
	ctx := context.Background()
	if err := st.PutCamera(ctx, store.Camera{ID: "cam1", Name: "yard", Enabled: true}); err != nil {
		t.Fatalf("put camera: %v", err)
	}
	lens := store.Lens{ID: "cam1#1", CameraID: "cam1", Channel: 1, Name: "lens1", Record: true, Enabled: true}
	if err := st.PutLens(ctx, lens); err != nil {
		t.Fatalf("put lens: %v", err)
	}
	now := time.Now()
	if _, err := st.InsertSegment(ctx, store.Segment{
		LensID: lens.ID, Path: "/tmp/a.mp4",
		StartMS: now.Add(-ago - time.Minute).UnixMilli(),
		EndMS:   now.Add(-ago).UnixMilli(),
	}); err != nil {
		t.Fatalf("insert segment: %v", err)
	}
	rt.mu.Lock()
	rt.camStatus = map[string]int{"cam1": 4}
	rt.mu.Unlock()
	return lens, now
}

func openAlerts(t *testing.T, st *store.Store) []store.Alert {
	t.Helper()
	open, err := st.ListAlerts(context.Background(), store.AlertFilter{Open: true})
	if err != nil {
		t.Fatalf("list alerts: %v", err)
	}
	return open
}

// A stop of one minute must page someone. Before the live bound the same state
// needed fifteen minutes of silence, and a camera that stopped and came back in
// four produced no gap alert at all.
func TestAShortStopIsCaughtInsideTheLiveBound(t *testing.T) {
	rt, st := alertTestRuntime(t)
	lens, now := liveLensFixture(t, rt, st, 60*time.Second)

	stopped := now.UnixMilli() - 60_000
	rt.recStatsOverride = func() []recorder.RecorderStats {
		return []recorder.RecorderStats{{
			Lens: lens.ID, Open: true, Mode: "continuous",
			LastWriteMS: stopped, LastVideoMS: stopped,
		}}
	}
	if err := rt.checkAlerts(context.Background(), now); err != nil {
		t.Fatalf("check: %v", err)
	}
	open := openAlerts(t, st)
	if len(open) != 1 || open[0].Kind != AlertRecordGap || open[0].Subject != lens.ID {
		t.Fatalf("want one record_gap alert after a minute without video, got %+v", open)
	}
	if want := "没有写入画面"; !contains(open[0].Detail, want) {
		t.Fatalf("detail %q does not say what happened (%q)", open[0].Detail, want)
	}
}

// A camera that keeps sending audio while its picture is gone produces a file
// that grows, closes on time and looks healthy in every count. Only the video
// stamp tells the truth.
func TestAudioOnlyWritesDoNotCountAsRecording(t *testing.T) {
	rt, st := alertTestRuntime(t)
	lens, now := liveLensFixture(t, rt, st, 90*time.Second)

	rt.recStatsOverride = func() []recorder.RecorderStats {
		return []recorder.RecorderStats{{
			Lens: lens.ID, Open: true, Mode: "continuous",
			LastWriteMS: now.UnixMilli() - 2_000,  // audio still arriving
			LastVideoMS: now.UnixMilli() - 90_000, // picture stopped 90 s ago
		}}
	}
	if err := rt.checkAlerts(context.Background(), now); err != nil {
		t.Fatalf("check: %v", err)
	}
	open := openAlerts(t, st)
	if len(open) != 1 || open[0].Kind != AlertRecordGap {
		t.Fatalf("want a record_gap for audio-only writes, got %+v", open)
	}
}

// Motion recording is supposed to have long stretches with nothing written.
// Applying the continuous bound there would page the owner all night.
func TestMotionLensIsNotPagedByTheLiveBound(t *testing.T) {
	rt, st := alertTestRuntime(t)
	lens, now := liveLensFixture(t, rt, st, 2*time.Minute)

	rt.recStatsOverride = func() []recorder.RecorderStats {
		return []recorder.RecorderStats{{
			Lens: lens.ID, Open: true, Mode: "motion",
			LastWriteMS: now.UnixMilli() - 600_000,
			LastVideoMS: now.UnixMilli() - 600_000,
		}}
	}
	if err := rt.checkAlerts(context.Background(), now); err != nil {
		t.Fatalf("check: %v", err)
	}
	if open := openAlerts(t, st); len(open) != 0 {
		t.Fatalf("a motion lens was paged for not recording: %+v", open)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
