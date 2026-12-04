package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"kanjia/internal/logs"
	"kanjia/internal/store"
)

const (
	viewerPass  = "looker-pass-1234"
	viewerPass2 = "looker-pass-5678"
)

// TestLogsEndpoint covers the three things that matter about GET /api/logs:
// it returns what was logged, it filters by level, and it is not readable by a
// read-only account (it carries request paths and client addresses).
func TestLogsEndpoint(t *testing.T) {
	h := newHarness(t)
	tok := h.login(t)

	log := slog.New(logs.NewHandler(slog.NewTextHandler(io.Discard, nil), h.logs))
	log.Info("camera started", "camera", "indoor")
	log.Warn("upstream ended", "camera", "yard", "attempt", 3)
	log.Error("http server", "err", "listen tcp :8600: bind: address already in use")

	res, body := h.do(t, "GET", "/api/logs", tok, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %v", res.StatusCode, body)
	}
	entries, _ := body["entries"].([]any)
	if len(entries) != 2 {
		t.Fatalf("default level warn should hide info: got %d entries (%v)", len(entries), entries)
	}
	first, _ := entries[0].(map[string]any)
	if first["msg"] != "http server" {
		t.Fatalf("newest first, got %v", first["msg"])
	}

	_, body = h.do(t, "GET", "/api/logs?level=info", tok, nil)
	if entries, _ := body["entries"].([]any); len(entries) != 3 {
		t.Fatalf("level=info: want 3, got %d", len(entries))
	}

	_, body = h.do(t, "GET", "/api/logs?level=error&q=bind", tok, nil)
	entries, _ = body["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("q=bind: want 1, got %d", len(entries))
	}

	counts, _ := body["counts"].(map[string]any)
	if counts["error"] != float64(1) || counts["warn"] != float64(1) {
		t.Fatalf("counts = %v", counts)
	}

	// A viewer must not read the log. New accounts start with "must change
	// password", so walk through it the way a person would.
	if _, err := h.as.CreateUser(t.Context(), "looker", viewerPass, store.RoleViewer, "127.0.0.1"); err != nil {
		t.Fatalf("create viewer: %v", err)
	}
	viewerTok := loginAs(t, h, "looker", viewerPass)
	if res, body := h.do(t, "POST", "/api/auth/password", viewerTok, map[string]string{
		"old": viewerPass, "new": viewerPass2,
	}); res.StatusCode != http.StatusOK {
		t.Fatalf("viewer password change: %d %v", res.StatusCode, body)
	}
	vtok := loginAs(t, h, "looker", viewerPass2)
	if res, body := h.do(t, "GET", "/api/logs", vtok, nil); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer: want 403, got %d %v", res.StatusCode, body)
	}
}

// TestQueryForLogRedacts makes sure the access log can explain a 400 without
// writing a bearer token to disk.
func TestQueryForLogRedacts(t *testing.T) {
	got := queryForLog("lens=indoor&from=abc&t=secret-token&password=hunter2")
	for _, bad := range []string{"secret-token", "hunter2"} {
		if strings.Contains(got, bad) {
			t.Fatalf("%q leaked into %q", bad, got)
		}
	}
	for _, want := range []string{"lens=indoor", "from=abc", "t=redacted", "password=redacted"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q missing from %q", want, got)
		}
	}
	if queryForLog("") != "" {
		t.Fatalf("empty query should stay empty")
	}
	if long := queryForLog("sdp=" + strings.Repeat("a", 400)); len(long) > 160 {
		t.Fatalf("long value not truncated: %d bytes", len(long))
	}
}
