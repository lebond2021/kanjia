package runtime

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"kanjia/internal/config"
	"kanjia/internal/store"
)

func newTestRuntime(t *testing.T) *Runtime {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("data_dir: "+filepath.ToSlash(dir)+"\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatalf("ensure dirs: %v", err)
	}
	st, err := store.Open(filepath.Join(dir, "kanjia.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return New(cfg, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestSaveAndLoadCredentials(t *testing.T) {
	r := newTestRuntime(t)
	ctx := context.Background()
	exp := time.Now().Add(50 * time.Hour).Truncate(time.Second)

	want := credentials{
		Token: "access-token-value", Refresh: "refresh-token-value",
		Device: "mico.abc", PassToken: "pass-token-value", UserID: 314355753, Expires: exp,
	}
	r.saveCredentials(ctx, want)
	got := r.loadCredentials(ctx)
	if got.Token != want.Token || got.Refresh != want.Refresh || got.Device != want.Device {
		t.Fatalf("credentials = %+v", got)
	}
	if got.PassToken != want.PassToken || got.UserID != want.UserID {
		t.Fatalf("pass token state = %+v", got)
	}
	if !got.Expires.Equal(exp) {
		t.Fatalf("expires = %v, want %v", got.Expires, exp)
	}
}

func TestLoadCredentialsFallsBackToConfig(t *testing.T) {
	r := newTestRuntime(t)
	r.cfg.Xiaomi.Token = "from-config"
	r.cfg.Xiaomi.DeviceID = "mico.config"
	got := r.loadCredentials(context.Background())
	if got.Token != "from-config" || got.Device != "mico.config" {
		t.Fatalf("credentials = %+v", got)
	}
	if got.Refresh != "" || !got.Expires.IsZero() {
		t.Fatalf("unexpected refresh=%q expires=%v", got.Refresh, got.Expires)
	}
}

func TestEnsureFreshSkipsWithoutRefreshToken(t *testing.T) {
	r := newTestRuntime(t)
	got := r.ensureFresh(context.Background(), credentials{Token: "tok"})
	if got.Token != "tok" || got.Refresh != "" || !got.Expires.IsZero() {
		t.Fatalf("unexpected result %+v", got)
	}
}

func TestEnsureFreshSkipsWhenFresh(t *testing.T) {
	r := newTestRuntime(t)
	exp := time.Now().Add(48 * time.Hour)
	got := r.ensureFresh(context.Background(), credentials{Token: "tok", Refresh: "refresh", Expires: exp})
	if got.Token != "tok" || got.Refresh != "refresh" || !got.Expires.Equal(exp) {
		t.Fatalf("refresh should have been skipped, got %+v", got)
	}
	if r.tokenErr != "" {
		t.Fatalf("unexpected error recorded: %s", r.tokenErr)
	}
}

func TestDeviceCandidatesOrder(t *testing.T) {
	r := newTestRuntime(t)
	r.cfg.Xiaomi.DeviceID = "mico.cfg"
	got := r.deviceCandidates("mico.stored")
	if len(got) < 2 || got[0] != "mico.stored" || got[1] != "mico.cfg" {
		t.Fatalf("candidates = %v", got)
	}
	for _, d := range got {
		if d == "" {
			t.Fatalf("empty candidate in %v", got)
		}
	}
	// A stored device identical to the configured one must not be repeated.
	got = r.deviceCandidates("mico.cfg")
	if len(got) < 2 || got[0] != "mico.cfg" || got[1] == "mico.cfg" {
		t.Fatalf("dedup failed: %v", got)
	}
}

func TestRandomDeviceFormat(t *testing.T) {
	d := randomDevice()
	if len(d) < 10 || d[:5] != "mico." {
		t.Fatalf("device = %q", d)
	}
	if d == randomDevice() {
		t.Fatalf("device ids should differ")
	}
}

func TestTokenStatus(t *testing.T) {
	r := newTestRuntime(t)
	exp := time.Now().Add(2 * time.Hour)
	r.mu.Lock()
	r.token = "tok"
	r.refreshToken = "refresh"
	r.tokenDevice = "mico.dev"
	r.passToken = "pass"
	r.tokenExpires = exp
	r.mu.Unlock()

	st := r.TokenStatus()
	if !st.HasToken || !st.HasRefresh || !st.HasPassToken || st.DeviceID != "mico.dev" {
		t.Fatalf("status = %+v", st)
	}
	if st.ExpiresAtMS != exp.UnixMilli() {
		t.Fatalf("expires = %d, want %d", st.ExpiresAtMS, exp.UnixMilli())
	}
	if st.RemainingSec <= 0 || st.RemainingSec > 7200 {
		t.Fatalf("remaining = %d", st.RemainingSec)
	}
}
