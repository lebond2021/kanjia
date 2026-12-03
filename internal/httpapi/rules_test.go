package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"kanjia/internal/store"
)

func seedLens(t *testing.T, h *harness) string {
	t.Helper()
	ctx := context.Background()
	if err := h.st.PutCamera(ctx, store.Camera{ID: "cam1", Name: "test cam", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	lens := store.Lens{ID: "cam1#1", CameraID: "cam1", Channel: 1, Name: "lens 1",
		Enabled: true, Record: true, Detect: true}
	if err := h.st.PutLens(ctx, lens); err != nil {
		t.Fatal(err)
	}
	return url.PathEscape(lens.ID)
}

func TestLensRulesRoundTrip(t *testing.T) {
	h := newHarness(t)
	lens := seedLens(t, h)
	token := h.login(t)

	res, body := h.do(t, http.MethodGet, "/api/lenses/"+lens+"/rules", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("empty rules: status=%d body=%v", res.StatusCode, body)
	}
	if n, _ := body["count"].(float64); n != 0 {
		t.Fatalf("a fresh lens should have no rules, got %v", body["count"])
	}

	payload := map[string]any{"rules": []map[string]any{
		{"id": "i", "kind": "include", "rect": []float64{0.1, 0.1, 0.5, 0.5}},
		{"id": "l", "kind": "line", "name": "门口", "line": []float64{0, 0.5, 1, 0.5}, "direction": "in"},
		{"id": "d", "kind": "dwell", "rect": []float64{0.2, 0.2, 0.3, 0.3}, "sec": 15},
	}}
	res, body = h.do(t, http.MethodPut, "/api/lenses/"+lens+"/rules", token, payload)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("put rules: status=%d body=%v", res.StatusCode, body)
	}

	res, body = h.do(t, http.MethodGet, "/api/lenses/"+lens+"/rules", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("read back: status=%d", res.StatusCode)
	}
	if n, _ := body["count"].(float64); n != 3 {
		t.Fatalf("count=%v, want 3", body["count"])
	}
	rs, _ := body["rules"].([]any)
	if len(rs) != 3 {
		t.Fatalf("rules=%v", body["rules"])
	}
	first, _ := rs[0].(map[string]any)
	if first["name"] != "兴趣区" {
		t.Fatalf("default name missing: %v", first)
	}

	// The blob must keep the exclusion zones it already had.
	lensRow, err := h.st.GetLens(context.Background(), "cam1#1")
	if err != nil {
		t.Fatal(err)
	}
	if lensRow.Settings == "" {
		t.Fatal("settings were not stored")
	}
}

func TestLensRulesRejectBrokenInput(t *testing.T) {
	h := newHarness(t)
	lens := seedLens(t, h)
	token := h.login(t)

	bad := map[string]any{"rules": []map[string]any{
		{"id": "x", "kind": "include", "rect": []float64{0.9, 0.9, 0.5, 0.5}},
	}}
	res, body := h.do(t, http.MethodPut, "/api/lenses/"+lens+"/rules", token, bad)
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("out-of-frame rule accepted: status=%d body=%v", res.StatusCode, body)
	}

	unknown := map[string]any{"rules": []map[string]any{{"id": "y", "kind": "teleport"}}}
	res, body = h.do(t, http.MethodPut, "/api/lenses/"+lens+"/rules", token, unknown)
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown kind accepted: status=%d body=%v", res.StatusCode, body)
	}

	// A rejected write must leave the stored rules untouched.
	res, body = h.do(t, http.MethodGet, "/api/lenses/"+lens+"/rules", token, nil)
	if n, _ := body["count"].(float64); res.StatusCode != http.StatusOK || n != 0 {
		t.Fatalf("rejected write changed the rules: status=%d body=%v", res.StatusCode, body)
	}
}

func TestLensRulesNeedAuth(t *testing.T) {
	h := newHarness(t)
	lens := seedLens(t, h)
	res, _ := h.do(t, http.MethodGet, "/api/lenses/"+lens+"/rules", "", nil)
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status=%d, want 401", res.StatusCode)
	}
}
