package httpapi

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kanjia/internal/auth"
	"kanjia/internal/config"
	"kanjia/internal/logs"
	"kanjia/internal/store"
)

const testPassword = "kanjia-test-password"

type harness struct {
	srv  *httptest.Server
	cfg  config.Config
	st   *store.Store
	as   *auth.Service
	logs *logs.Sink
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWith(t, nil)
}

// newHarnessWith is newHarness plus a running side. Tests that only read the
// database pass nil and get the "runtime_unavailable" answers.
func newHarnessWith(t *testing.T, live Live) *harness {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("data_dir: "+filepath.ToSlash(dir)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	as := auth.New(st, log)
	t.Setenv("KANJIA_INITIAL_PASSWORD", testPassword)
	if _, _, created, err := as.Bootstrap(t.Context(), filepath.Join(dir, "initial-admin.txt")); err != nil || !created {
		t.Fatalf("bootstrap: created=%v err=%v", created, err)
	}

	sink, err := logs.New(logs.Options{Buffer: 200})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sink.Close() })
	srv := httptest.NewServer(New(Deps{Cfg: cfg, Store: st, Auth: as, Log: log, Logs: sink, Live: live}))
	t.Cleanup(srv.Close)
	return &harness{srv: srv, cfg: cfg, st: st, as: as, logs: sink}
}

func (h *harness) do(t *testing.T, method, path, token string, body any) (*http.Response, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, h.srv.URL+path, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := h.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res, out
}

func TestHealthAndVersion(t *testing.T) {
	h := newHarness(t)
	res, body := h.do(t, http.MethodGet, "/api/health", "", nil)
	if res.StatusCode != http.StatusOK || body["ok"] != true {
		t.Fatalf("health: %d %v", res.StatusCode, body)
	}
	res, body = h.do(t, http.MethodGet, "/api/version", "", nil)
	if res.StatusCode != http.StatusOK || body["version"] == "" {
		t.Fatalf("version: %d %v", res.StatusCode, body)
	}
}

func TestLoginFlow(t *testing.T) {
	h := newHarness(t)

	res, body := h.do(t, http.MethodGet, "/api/auth/status", "", nil)
	if res.StatusCode != http.StatusOK || body["bootstrapped"] != true || body["authenticated"] != false {
		t.Fatalf("status: %d %v", res.StatusCode, body)
	}

	res, body = h.do(t, http.MethodPost, "/api/auth/login", "", map[string]string{
		"username": "admin", "password": "nope",
	})
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad login: %d %v", res.StatusCode, body)
	}

	res, body = h.do(t, http.MethodPost, "/api/auth/login", "", map[string]string{
		"username": "admin", "password": testPassword,
	})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("login: %d %v", res.StatusCode, body)
	}
	token, _ := body["token"].(string)
	if token == "" {
		t.Fatal("no token returned")
	}
	if body["must_change_password"] != true {
		t.Fatal("bootstrap account must be flagged for password change")
	}

	// The flag blocks everything but status/password/logout.
	res, body = h.do(t, http.MethodGet, "/api/system/info", token, nil)
	if res.StatusCode != http.StatusForbidden || body["code"] != "password_change_required" {
		t.Fatalf("gate: %d %v", res.StatusCode, body)
	}

	res, body = h.do(t, http.MethodPost, "/api/auth/password", token, map[string]string{
		"old": testPassword, "new": "a-new-longer-password",
	})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("change password: %d %v", res.StatusCode, body)
	}

	res, body = h.do(t, http.MethodGet, "/api/system/info", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("system info: %d %v", res.StatusCode, body)
	}
	if _, ok := body["counts"]; !ok {
		t.Fatalf("system info missing counts: %v", body)
	}

	res, _ = h.do(t, http.MethodPost, "/api/auth/logout", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("logout: %d", res.StatusCode)
	}
	res, _ = h.do(t, http.MethodGet, "/api/system/info", token, nil)
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("token still valid after logout: %d", res.StatusCode)
	}
}

func TestRequiresToken(t *testing.T) {
	h := newHarness(t)
	for _, path := range []string{"/api/system/info"} {
		res, _ := h.do(t, http.MethodGet, path, "", nil)
		if res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s without token: %d", path, res.StatusCode)
		}
		res, _ = h.do(t, http.MethodGet, path, "bogus-token", nil)
		if res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s with bogus token: %d", path, res.StatusCode)
		}
	}
}

func TestLoginRateLimit(t *testing.T) {
	h := newHarness(t)
	for i := 0; i < 5; i++ {
		res, _ := h.do(t, http.MethodPost, "/api/auth/login", "", map[string]string{
			"username": "admin", "password": "wrong",
		})
		if res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i, res.StatusCode)
		}
	}
	res, body := h.do(t, http.MethodPost, "/api/auth/login", "", map[string]string{
		"username": "admin", "password": testPassword,
	})
	if res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected lockout, got %d %v", res.StatusCode, body)
	}
}

func TestRejectUnknownFields(t *testing.T) {
	h := newHarness(t)
	res, body := h.do(t, http.MethodPost, "/api/auth/login", "", map[string]string{
		"username": "admin", "password": testPassword, "extra": "x",
	})
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown field accepted: %d %v", res.StatusCode, body)
	}
}

func TestFrontendFallback(t *testing.T) {
	h := newHarness(t)
	res, err := h.srv.Client().Get(h.srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("index: %d", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("content type = %q", ct)
	}
	res2, err := h.srv.Client().Get(h.srv.URL + "/some/spa/route")
	if err != nil {
		t.Fatal(err)
	}
	defer res2.Body.Close()
	if res2.StatusCode != http.StatusOK {
		t.Fatalf("spa fallback: %d", res2.StatusCode)
	}
}
