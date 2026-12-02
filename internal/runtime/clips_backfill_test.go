package runtime

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"kanjia/internal/store"
)

// seedEvent inserts an event that finished a while ago.
func seedEvent(t *testing.T, st *store.Store, lens string, startMS, endMS int64) int64 {
	t.Helper()
	id, err := st.InsertEvent(context.Background(), store.Event{
		LensID: lens, Type: "motion", StartMS: startMS, EndMS: endMS,
		Score: 0.5, ThumbPath: "/tmp/thumb.jpg",
	})
	if err != nil {
		t.Fatalf("insert event: %v", err)
	}
	return id
}

func TestBackfillClipsDryRunCountsCandidates(t *testing.T) {
	root := t.TempDir()
	rt, st := reconcileRuntime(t, root)
	now := time.Now().UnixMilli()
	start := now - int64(10*time.Minute/time.Millisecond)
	lens := "cam1#1"
	seedEvent(t, st, lens, start, start+6000)
	if _, err := st.InsertSegment(context.Background(), store.Segment{
		LensID: lens, Path: filepath.Join(root, "cam1", "1", "20261201", "120000.mp4"),
		StartMS: start, EndMS: start + 30000, Closed: true,
	}); err != nil {
		t.Fatalf("insert segment: %v", err)
	}

	rep, err := rt.BackfillClips(context.Background(), 10, true)
	if err != nil {
		t.Fatalf("backfill: %v", err)
	}
	if rep.Candidates != 1 || rep.Made != 1 || rep.Failed != 0 {
		t.Fatalf("report = %+v", rep)
	}
	// Dry run must not touch the event row.
	ev, err := st.ListEvents(context.Background(), store.EventFilter{LensID: lens, Limit: 5})
	if err != nil || len(ev) != 1 {
		t.Fatalf("list: %v %d", err, len(ev))
	}
	if ev[0].ClipPath != "" {
		t.Fatalf("dry run wrote clip path %q", ev[0].ClipPath)
	}
}

func TestBackfillClipsSkipsEventsWithoutSegment(t *testing.T) {
	rt, st := reconcileRuntime(t, t.TempDir())
	start := time.Now().Add(-time.Hour).UnixMilli()
	seedEvent(t, st, "cam9#1", start, start+5000)

	rep, err := rt.BackfillClips(context.Background(), 10, true)
	if err != nil {
		t.Fatalf("backfill: %v", err)
	}
	if rep.Candidates != 1 || rep.Skipped != 1 || rep.Made != 0 {
		t.Fatalf("report = %+v", rep)
	}
}

func TestBackfillClipsIgnoresFreshEvents(t *testing.T) {
	rt, st := reconcileRuntime(t, t.TempDir())
	start := time.Now().Add(-10 * time.Second).UnixMilli()
	seedEvent(t, st, "cam1#1", start, start+3000)

	rep, err := rt.BackfillClips(context.Background(), 10, true)
	if err != nil {
		t.Fatalf("backfill: %v", err)
	}
	if rep.Candidates != 0 {
		t.Fatalf("expected fresh events to be ignored, got %+v", rep)
	}
}
