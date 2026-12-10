package httpapi

import (
	"context"
	"net/http"
	"testing"

	"kanjia/internal/runtime"
)

type healthLive struct {
	Live
	report runtime.MediaHealthReport
	calls  int
}

func (h *healthLive) MediaHealth(ctx context.Context) runtime.MediaHealthReport {
	h.calls++
	return h.report
}

// The endpoint exists to answer "is video actually flowing": every field that
// distinguishes a black picture from a working camera has to survive the round
// trip, otherwise the page is back to showing an int.
func TestMediaHealthReportsTheTimestamps(t *testing.T) {
	live := &healthLive{report: runtime.MediaHealthReport{
		AtMS:    1700000000000,
		Storage: runtime.StorageHealth{Root: "/data/recordings", Volume: "ext4 /dev/sdb1", OK: true},
		Cameras: []runtime.MediaHealth{{
			ID: "cam1", Name: "front", Source: "rtsp", Transport: "tcp", Enabled: true, Online: true,
			Codec: "h264", Running: true, Subs: 2, Frames: 4321, Reconnects: 3, Resets: 4,
			LastFrameMS: 1700000000000, LastKeyMS: 1699999998000, FirstFrameMS: 412,
			Lenses: []runtime.LensHealth{{
				Lens: "cam1#1", Recording: true, Open: true, Bytes: 2048, Segments: 7,
				SegErrors: 1, LastEndMS: 1699999990000, Mode: "continuous",
			}},
		}},
	}}
	h := newHarnessWith(t, live)
	token := h.login(t)

	res, body := h.do(t, http.MethodGet, "/api/cameras/health", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, body %v", res.StatusCode, body)
	}
	rep, _ := body["report"].(map[string]any)
	if rep == nil {
		t.Fatalf("no report in %v", body)
	}
	cams, _ := rep["cameras"].([]any)
	if len(cams) != 1 {
		t.Fatalf("cameras = %v", rep["cameras"])
	}
	c := cams[0].(map[string]any)
	if c["last_frame_ms"].(float64) != 1700000000000 || c["first_frame_ms"].(float64) != 412 {
		t.Fatalf("timestamps lost: %v", c)
	}
	if c["codec"] != "h264" || c["online"] != true {
		t.Fatalf("codec/online lost: %v", c)
	}
	lenses, _ := c["lenses"].([]any)
	if len(lenses) != 1 {
		t.Fatalf("lenses = %v", c["lenses"])
	}
	l := lenses[0].(map[string]any)
	if l["recording"] != true || l["segment_errors"].(float64) != 1 {
		t.Fatalf("recording state lost: %v", l)
	}
	st, _ := rep["storage"].(map[string]any)
	if st["ok"] != true || st["volume"] == "" {
		t.Fatalf("storage state lost: %v", rep["storage"])
	}
	if live.calls != 1 {
		t.Fatalf("runtime called %d times, want 1", live.calls)
	}
}

// A viewer may look at the health report; it is read-only.
func TestMediaHealthIsReadableByAViewer(t *testing.T) {
	h := newHarnessWith(t, &healthLive{})
	admin := h.login(t)
	if res, body := h.do(t, http.MethodPost, "/api/users", admin, map[string]any{
		"username": "watcher", "password": "watcher-pass-1234", "role": "viewer",
	}); res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
		t.Fatalf("create viewer: %d %v", res.StatusCode, body)
	}
	viewer := loginAs(t, h, "watcher", "watcher-pass-1234")
	// A fresh account has to replace its password before it can read anything.
	if res, body := h.do(t, http.MethodPost, "/api/auth/password", viewer, map[string]string{
		"old": "watcher-pass-1234", "new": "watcher-pass-5678",
	}); res.StatusCode != http.StatusOK {
		t.Fatalf("viewer password change: %d %v", res.StatusCode, body)
	}
	viewer = loginAs(t, h, "watcher", "watcher-pass-5678")

	res, body := h.do(t, http.MethodGet, "/api/cameras/health", viewer, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("viewer status = %d, body %v", res.StatusCode, body)
	}
}

func TestMediaHealthWithoutRuntimeSaysSo(t *testing.T) {
	h := newHarness(t)
	token := h.login(t)
	res, _ := h.do(t, http.MethodGet, "/api/cameras/health", token, nil)
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", res.StatusCode)
	}
}
