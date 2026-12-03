package runtime

import (
	"testing"
	"time"

	"kanjia/internal/ai"
	"kanjia/internal/track"
)

// det(...) is shared with static_test.go: det(class, x, y, w, h).

func TestAttachTracksDropsSingleFrameHits(t *testing.T) {
	a := &lensAI{lens: "t", tracker: track.New()}
	now := time.Unix(0, 0)

	first := a.attachTracks([]ai.Detection{det(0, 0.4, 0.4, 0.1, 0.2)}, now)
	if len(first) != 0 {
		t.Fatalf("a single-frame detection became an event: %+v", first)
	}
	if got := a.droppedTransient.Load(); got != 1 {
		t.Fatalf("droppedTransient = %d, want 1", got)
	}

	second := a.attachTracks([]ai.Detection{det(0, 0.41, 0.4, 0.1, 0.2)}, now.Add(500*time.Millisecond))
	if len(second) != 1 {
		t.Fatalf("a confirmed track was dropped: %+v", second)
	}
	if second[0].TrackID == 0 {
		t.Fatal("confirmed detection has no track id")
	}
	if a.droppedTransient.Load() != 1 {
		t.Fatal("droppedTransient moved for a confirmed track")
	}
}

func TestAttachTracksKeepsIdentityPerObject(t *testing.T) {
	a := &lensAI{lens: "t", tracker: track.New()}
	now := time.Unix(0, 0)
	left := det(0, 0.10, 0.40, 0.08, 0.18)
	right := det(0, 0.70, 0.40, 0.08, 0.18)

	a.attachTracks([]ai.Detection{left, right}, now)
	got := a.attachTracks([]ai.Detection{right, left}, now.Add(500*time.Millisecond))
	if len(got) != 2 {
		t.Fatalf("got %d tracks", len(got))
	}
	if got[0].TrackID == got[1].TrackID {
		t.Fatalf("both objects share track %d", got[0].TrackID)
	}
	// Identity follows the box, not the position in the detection list.
	ids := map[float64]int64{got[0].Box.X: got[0].TrackID, got[1].Box.X: got[1].TrackID}
	if ids[0.10] == ids[0.70] {
		t.Fatal("ids did not follow the boxes")
	}
}

func TestAttachTracksAgesOnEmptyFrames(t *testing.T) {
	a := &lensAI{lens: "t", tracker: track.New()}
	now := time.Unix(0, 0)
	a.attachTracks([]ai.Detection{det(0, 0.4, 0.4, 0.1, 0.2)}, now)
	a.attachTracks([]ai.Detection{det(0, 0.4, 0.4, 0.1, 0.2)}, now.Add(500*time.Millisecond))

	// Six empty frames are more than the tracker tolerates, so the object that
	// reappears afterwards is a new identity rather than the old one.
	for i := 0; i < 6; i++ {
		if got := a.attachTracks(nil, now.Add(time.Duration(i+2)*500*time.Millisecond)); got != nil {
			t.Fatalf("empty frame produced %d detections", len(got))
		}
	}
	again := a.attachTracks([]ai.Detection{det(0, 0.4, 0.4, 0.1, 0.2)}, now.Add(5*time.Second))
	if len(again) != 0 {
		t.Fatalf("expired track was reused immediately: %+v", again)
	}
}
