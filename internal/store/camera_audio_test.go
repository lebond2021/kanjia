package store

import (
	"context"
	"path/filepath"
	"testing"
)

// The audio capability decides whether the recorder declares an Opus track.
// Unknown has to survive a restart as unknown, "no" has to stay "no" (otherwise
// every silent camera gets an empty track again), and a nonsense value has to
// be refused instead of quietly becoming a capability.
func TestCameraAudioCapabilityRoundtrip(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	cam := Camera{ID: "cam1", Name: "yard", Source: CameraSourceRTSP, Channels: 1, Enabled: true}
	if err := st.PutCamera(ctx, cam); err != nil {
		t.Fatalf("put camera: %v", err)
	}
	if err := st.PutLens(ctx, Lens{ID: "cam1#1", CameraID: "cam1", Channel: 1, Record: true, Enabled: true}); err != nil {
		t.Fatalf("put lens: %v", err)
	}

	v, err := st.CameraAudioOfLens(ctx, "cam1#1")
	if err != nil {
		t.Fatalf("read capability: %v", err)
	}
	if v != AudioUnknown {
		t.Fatalf("a camera that was never opened reports %d, want %d", v, AudioUnknown)
	}

	if err := st.SetCameraAudio(ctx, "cam1", AudioYes); err != nil {
		t.Fatalf("set yes: %v", err)
	}
	if v, err = st.CameraAudioOfLens(ctx, "cam1#1"); err != nil || v != AudioYes {
		t.Fatalf("after set yes: %d err=%v", v, err)
	}

	if err := st.SetCameraAudio(ctx, "cam1", AudioNo); err != nil {
		t.Fatalf("set no: %v", err)
	}
	if v, err = st.CameraAudioOfLens(ctx, "cam1#1"); err != nil || v != AudioNo {
		t.Fatalf("after set no: %d err=%v", v, err)
	}
	if v, err = st.CameraAudio(ctx, "cam1"); err != nil || v != AudioNo {
		t.Fatalf("by camera id: %d err=%v", v, err)
	}

	if err := st.SetCameraAudio(ctx, "cam1", 7); err == nil {
		t.Fatal("7 is not a capability, but the store accepted it")
	}
	if v, err = st.CameraAudioOfLens(ctx, "cam1#1"); err != nil || v != AudioNo {
		t.Fatalf("a refused write changed the stored value: %d err=%v", v, err)
	}
}
