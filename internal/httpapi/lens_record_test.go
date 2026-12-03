package httpapi

import (
	"net/http"
	"testing"

	"kanjia/internal/recorder"
)

// The per-lens recording mode is stored on the lens row and validated on the
// way in; the global default lives in the settings payload.
func TestLensRecordMode(t *testing.T) {
	h := newHarness(t)
	token := h.login(t)

	res, body := h.do(t, http.MethodPost, "/api/cameras", token, map[string]any{
		"name": "yard", "model": "isa.camera.hlmax", "did": "1066217603", "host": "192.168.50.14", "channels": 1,
	})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create camera: %d %v", res.StatusCode, body)
	}
	camID, _ := body["id"].(string)
	lensURL := "/api/lenses/" + camID + "%231"

	res, body = h.do(t, http.MethodPatch, lensURL, token, map[string]any{"record_mode": recorder.ModeMotion})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("patch record_mode: %d %v", res.StatusCode, body)
	}
	lens, err := h.st.GetLens(t.Context(), camID+"#1")
	if err != nil {
		t.Fatalf("get lens: %v", err)
	}
	if lens.RecordMode != recorder.ModeMotion {
		t.Fatalf("record_mode = %q, want motion", lens.RecordMode)
	}

	// An empty value means "inherit", and a nonsense value is refused.
	if res, body = h.do(t, http.MethodPatch, lensURL, token, map[string]any{"record_mode": ""}); res.StatusCode != http.StatusOK {
		t.Fatalf("clearing record_mode: %d %v", res.StatusCode, body)
	}
	if lens, _ = h.st.GetLens(t.Context(), camID+"#1"); lens.RecordMode != "" {
		t.Fatalf("record_mode = %q after clearing, want empty", lens.RecordMode)
	}
	res, body = h.do(t, http.MethodPatch, lensURL, token, map[string]any{"record_mode": "sometimes"})
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad mode accepted: %d %v", res.StatusCode, body)
	}
	if lens, _ = h.st.GetLens(t.Context(), camID+"#1"); lens.RecordMode != "" {
		t.Fatalf("a rejected mode must not be stored: %q", lens.RecordMode)
	}
}
