package httpapi

import (
	"context"
	"net/http"
	"testing"
)

// seedAuditRows writes a trail through the store the same way the handlers do.
func seedAuditRows(t *testing.T, h *harness) {
	t.Helper()
	ctx := context.Background()
	for _, r := range []struct{ actor, action, detail string }{
		{"admin", "camera.create", "院子"},
		{"admin", "board.update", "大屏"},
		{"viewer", "logout", ""},
	} {
		if err := h.st.Audit(ctx, r.actor, r.action, r.detail, "10.0.0.9"); err != nil {
			t.Fatalf("audit: %v", err)
		}
	}
}

func TestAuditNeedsAToken(t *testing.T) {
	h := newHarness(t)
	res, body := h.do(t, http.MethodGet, "/api/audit", "", nil)
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous audit: %d %v", res.StatusCode, body)
	}
}

func TestAuditReturnsNewestFirstAndPages(t *testing.T) {
	h := newHarness(t)
	token := h.loginReady(t)
	seedAuditRows(t, h)

	res, body := h.do(t, http.MethodGet, "/api/audit?limit=2", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("audit: %d %v", res.StatusCode, body)
	}
	entries, _ := body["entries"].([]any)
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	first, _ := entries[0].(map[string]any)
	if first["action"] != "logout" {
		t.Fatalf("newest first, got %v", first["action"])
	}
	next, _ := body["next_before"].(float64)
	if next == 0 {
		t.Fatalf("full page must offer a cursor: %v", body)
	}

	// The second page must not repeat the first one.
	res, body = h.do(t, http.MethodGet, "/api/audit?limit=2&before="+auditItoa(int64(next)), token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("page 2: %d %v", res.StatusCode, body)
	}
	entries2, _ := body["entries"].([]any)
	if len(entries2) == 0 {
		t.Fatalf("page 2 empty: %v", body)
	}
	second, _ := entries2[0].(map[string]any)
	if second["id"] == first["id"] {
		t.Fatalf("page 2 repeated row %v", first["id"])
	}
}

func TestAuditFiltersByActor(t *testing.T) {
	h := newHarness(t)
	token := h.loginReady(t)
	seedAuditRows(t, h)

	res, body := h.do(t, http.MethodGet, "/api/audit?actor=viewer", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("audit by actor: %d %v", res.StatusCode, body)
	}
	entries, _ := body["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("viewer rows = %d, want 1: %v", len(entries), body)
	}
	if e, _ := entries[0].(map[string]any); e["action"] != "logout" {
		t.Fatalf("wrong row: %v", e)
	}
}

func TestAuditRejectsBadLimit(t *testing.T) {
	h := newHarness(t)
	token := h.loginReady(t)
	for _, q := range []string{"limit=0", "limit=501", "limit=abc", "since=-1"} {
		res, body := h.do(t, http.MethodGet, "/api/audit?"+q, token, nil)
		if res.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: %d %v", q, res.StatusCode, body)
		}
	}
}

func TestAuditFacetsListWhatIsThere(t *testing.T) {
	h := newHarness(t)
	token := h.loginReady(t)
	seedAuditRows(t, h)

	res, body := h.do(t, http.MethodGet, "/api/audit/facets", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("facets: %d %v", res.StatusCode, body)
	}
	actions, _ := body["actions"].([]any)
	if len(actions) == 0 {
		t.Fatalf("no actions: %v", body)
	}
	found := false
	for _, a := range actions {
		if m, _ := a.(map[string]any); m["action"] == "board.update" {
			found = true
		}
	}
	if !found {
		t.Fatalf("board.update missing from %v", actions)
	}
	actors, _ := body["actors"].([]any)
	if len(actors) != 2 {
		t.Fatalf("actors = %v", actors)
	}
}

func auditItoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
