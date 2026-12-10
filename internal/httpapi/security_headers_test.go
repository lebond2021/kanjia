package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

// TestSecurityHeaders pins the headers that every response carries. They are
// cheap, they apply to the JSON API and to the embedded web app alike, and the
// only way to keep them is to notice when they disappear.
func TestSecurityHeaders(t *testing.T) {
	h := newHarness(t)
	req, err := http.NewRequest("GET", h.srv.URL+"/api/health", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	want := map[string]string{
		"X-Frame-Options":        "SAMEORIGIN",
		"Referrer-Policy":        "same-origin",
		"X-Content-Type-Options": "nosniff",
	}
	for k, v := range want {
		if got := res.Header.Get(k); got != v {
			t.Fatalf("%s = %q, want %q", k, got, v)
		}
	}
	// The CSP is Report-Only on purpose: enforcing it before the player paths are
	// verified would break live view in a way only a camera would reveal.
	csp := res.Header.Get("Content-Security-Policy-Report-Only")
	if csp == "" {
		t.Fatalf("no report-only CSP on the response")
	}
	for _, must := range []string{"default-src 'self'", "object-src 'none'", "frame-ancestors 'self'"} {
		if !strings.Contains(csp, must) {
			t.Fatalf("CSP %q is missing %q", csp, must)
		}
	}
	if enforced := res.Header.Get("Content-Security-Policy"); enforced != "" {
		t.Fatalf("a CSP is already being enforced: %q", enforced)
	}
	if pp := res.Header.Get("Permissions-Policy"); !strings.Contains(pp, "camera=()") {
		t.Fatalf("Permissions-Policy = %q, want camera=()", pp)
	}
}
