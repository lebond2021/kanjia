package httpapi

import (
	"net/http"
	"testing"
)

func TestImportCamerasWithModes(t *testing.T) {
	h := newHarness(t)
	token := h.login(t)

	res, body := h.do(t, http.MethodPost, "/api/cameras/import", token, map[string]any{
		"items": []map[string]any{
			{"did": "111", "name": "客厅", "model": "mijia.camera.v3", "mode": "record"},
			{"did": "222", "name": "门口", "model": "chuangmi.camera.ipc019", "mode": "live"},
		},
	})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("import: status=%d body=%v", res.StatusCode, body)
	}
	if n, _ := body["count"].(float64); n != 2 {
		t.Fatalf("count = %v, want 2", body["count"])
	}

	res, body = h.do(t, http.MethodGet, "/api/cameras", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("list: status=%d", res.StatusCode)
	}
	cams, _ := body["cameras"].([]any)
	if len(cams) != 2 {
		t.Fatalf("got %d cameras, want 2", len(cams))
	}
	for _, raw := range cams {
		cam, _ := raw.(map[string]any)
		lenses, _ := cam["lenses"].([]any)
		if len(lenses) != 1 {
			t.Fatalf("camera %v has %d lenses, want 1", cam["name"], len(lenses))
		}
		lens, _ := lenses[0].(map[string]any)
		// record means the full pipeline; live means view only, which is the
		// record+detect pair both off.
		wantFull := cam["did"] == "111"
		if got := lens["record"].(bool); got != wantFull {
			t.Fatalf("%v: record = %v, want %v", cam["name"], got, wantFull)
		}
		if got := lens["detect"].(bool); got != wantFull {
			t.Fatalf("%v: detect = %v, want %v", cam["name"], got, wantFull)
		}
	}

	// Importing the same device twice must not make a second copy.
	res, body = h.do(t, http.MethodPost, "/api/cameras/import", token, map[string]any{
		"items": []map[string]any{{"did": "111", "name": "客厅", "mode": "record"}},
	})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("re-import: status=%d body=%v", res.StatusCode, body)
	}
	if n, _ := body["count"].(float64); n != 0 {
		t.Fatalf("re-import added %v cameras, want 0", body["count"])
	}
	skipped, _ := body["skipped"].([]any)
	if len(skipped) != 1 || skipped[0] != "111" {
		t.Fatalf("skipped = %v, want [111]", body["skipped"])
	}
}

func TestImportCamerasRejectsBadInput(t *testing.T) {
	h := newHarness(t)
	token := h.login(t)

	cases := []struct {
		name string
		body map[string]any
	}{
		{"no items", map[string]any{"items": []map[string]any{}}},
		{"missing did", map[string]any{"items": []map[string]any{{"name": "x"}}}},
		{"bad mode", map[string]any{"items": []map[string]any{{"did": "9", "mode": "always"}}}},
		{"too many", map[string]any{"items": []map[string]any{
			{"did": "1"}, {"did": "2"}, {"did": "3"}, {"did": "4"},
			{"did": "5"}, {"did": "6"}, {"did": "7"}, {"did": "8"}, {"did": "9"},
		}}},
	}
	for _, tc := range cases {
		res, body := h.do(t, http.MethodPost, "/api/cameras/import", token, tc.body)
		if res.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: status=%d body=%v, want 400", tc.name, res.StatusCode, body)
		}
	}

	// Nothing may have been created by the rejected calls.
	_, body := h.do(t, http.MethodGet, "/api/cameras", token, nil)
	if cams, _ := body["cameras"].([]any); len(cams) != 0 {
		t.Fatalf("rejected imports created %d cameras", len(cams))
	}
}

func TestImportCamerasNeedsAuth(t *testing.T) {
	h := newHarness(t)
	res, _ := h.do(t, http.MethodPost, "/api/cameras/import", "", map[string]any{
		"items": []map[string]any{{"did": "1"}},
	})
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status=%d, want 401", res.StatusCode)
	}
}
