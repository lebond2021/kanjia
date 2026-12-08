package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestCameraLowBandwidthRoundtrip(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	// Imported cameras carry no LAN address; the flag has to survive both a
	// create and an update, otherwise the small lane silently disappears.
	cam := Camera{ID: "cam2", Name: "away", Source: CameraSourceAuto, Channels: 1, Enabled: true}
	if err := st.PutCamera(ctx, cam); err != nil {
		t.Fatalf("put camera: %v", err)
	}
	got, err := st.GetCamera(ctx, "cam2")
	if err != nil {
		t.Fatalf("get camera: %v", err)
	}
	if got.LowBandwidth {
		t.Fatal("a fresh camera must not claim the small lane")
	}

	got.LowBandwidth = true
	got.Transport = CameraTransportWAN
	if err := st.PutCamera(ctx, got); err != nil {
		t.Fatalf("update camera: %v", err)
	}
	again, err := st.GetCamera(ctx, "cam2")
	if err != nil {
		t.Fatalf("get camera again: %v", err)
	}
	if !again.LowBandwidth || again.Transport != CameraTransportWAN {
		t.Fatalf("flags did not persist: %+v", again)
	}
}

func TestCamerasAndSegments(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	cam := Camera{ID: "cam1", Name: "yard", Model: "isa.camera.hlmax", DID: "1066217603", Channels: 2, Enabled: true}
	if err := st.PutCamera(ctx, cam); err != nil {
		t.Fatalf("put camera: %v", err)
	}
	if err := st.PutLens(ctx, Lens{ID: "cam1#1", CameraID: "cam1", Channel: 1, Record: true, Detect: true, Enabled: true}); err != nil {
		t.Fatalf("put lens: %v", err)
	}
	if err := st.PutLens(ctx, Lens{ID: "cam1#2", CameraID: "cam1", Channel: 2, Record: false, Enabled: true}); err != nil {
		t.Fatalf("put lens 2: %v", err)
	}

	got, err := st.GetCamera(ctx, "cam1")
	if err != nil {
		t.Fatalf("get camera: %v", err)
	}
	if got.Name != "yard" || got.Channels != 2 || !got.Enabled {
		t.Fatalf("camera roundtrip mismatch: %+v", got)
	}

	lenses, err := st.ListLenses(ctx, "cam1")
	if err != nil || len(lenses) != 2 {
		t.Fatalf("lenses: %v %d", err, len(lenses))
	}
	if lenses[1].Record {
		t.Fatal("lens 2 should have recording off")
	}

	off := false
	if err := st.SetLensFlags(ctx, "cam1#1", &off, nil); err != nil {
		t.Fatalf("set flags: %v", err)
	}
	l1, _ := st.GetLens(ctx, "cam1#1")
	if l1.Record {
		t.Fatal("record flag did not persist")
	}

	seg := Segment{
		LensID: "cam1#1", Path: "/rec/cam1/1/20261130/090000.mp4",
		StartMS: 1000, EndMS: 2000, Keyframes: []int64{0, 3350}, Bytes: 1234,
		Codec: "h265", Width: 2560, Height: 1440, Closed: true,
	}
	if _, err := st.InsertSegment(ctx, seg); err != nil {
		t.Fatalf("insert segment: %v", err)
	}
	// duplicate path must not create a second row
	if _, err := st.InsertSegment(ctx, seg); err != nil {
		t.Fatalf("insert duplicate: %v", err)
	}

	list, err := st.ListSegments(ctx, SegmentRange{LensID: "cam1#1"})
	if err != nil || len(list) != 1 {
		t.Fatalf("list segments: %v %d", err, len(list))
	}
	if len(list[0].Keyframes) != 2 || list[0].Keyframes[1] != 3350 {
		t.Fatalf("keyframes lost: %+v", list[0].Keyframes)
	}

	usage, err := st.SegmentUsage(ctx, "")
	if err != nil || usage.Count != 1 || usage.Bytes != 1234 {
		t.Fatalf("usage: %v %+v", err, usage)
	}

	path, err := st.DeleteSegment(ctx, list[0].ID)
	if err != nil || path != seg.Path {
		t.Fatalf("delete segment: %v %q", err, path)
	}
	if _, err := st.GetSegment(ctx, list[0].ID); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	// deleting a camera cascades into lenses
	if err := st.DeleteCamera(ctx, "cam1"); err != nil {
		t.Fatalf("delete camera: %v", err)
	}
	if _, err := st.GetLens(ctx, "cam1#1"); err != ErrNotFound {
		t.Fatalf("lens should be gone, got %v", err)
	}
}

func TestSegmentsBeforeAndOldest(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	for i, start := range []int64{1000, 5000, 9000} {
		_, err := st.InsertSegment(ctx, Segment{
			LensID: "l1", Path: filepath.Join("/rec", string(rune('a'+i))+".mp4"),
			StartMS: start, EndMS: start + 1000, Closed: true,
		})
		if err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}

	old, err := st.SegmentsBefore(ctx, 6500, 10)
	if err != nil || len(old) != 2 {
		t.Fatalf("segments before: %v %d", err, len(old))
	}
	if old[0].StartMS != 1000 || old[1].StartMS != 5000 {
		t.Fatalf("wrong order: %+v", old)
	}

	oldest, err := st.OldestSegments(ctx, 2)
	if err != nil || len(oldest) != 2 || oldest[0].StartMS != 1000 {
		t.Fatalf("oldest: %v %+v", err, oldest)
	}
}
