package login

import (
	"net/http"
	"testing"
	"time"
)

func TestStripPrefix(t *testing.T) {
	in := []byte(`&&&START&&&{"loginUrl":"https://x","lp":"https://y"}`)
	got := string(stripPrefix(in))
	if got[0] != '{' {
		t.Fatalf("prefix not stripped: %q", got)
	}
	if string(stripPrefix([]byte(`{"a":1}`))) != `{"a":1}` {
		t.Fatal("plain json must pass through")
	}
}

func TestCodeFrom(t *testing.T) {
	resp := &http.Response{Header: http.Header{}}
	resp.Header.Set("Location", "https://mico.api.mijia.tech/login_redirect?code=ABC123&state=kanjia")
	if got := codeFrom(resp, nil); got != "ABC123" {
		t.Fatalf("location code = %q", got)
	}
	if got := codeFrom(&http.Response{Header: http.Header{}}, []byte(`{"code":"XYZ_9"}`)); got != "XYZ_9" {
		t.Fatalf("json code = %q", got)
	}
	if got := codeFrom(&http.Response{Header: http.Header{}}, []byte(`{"code":0,"desc":""}`)); got != "" {
		t.Fatalf("zero code must not be treated as an authorization code, got %q", got)
	}
}

func TestDeviceIDStable(t *testing.T) {
	a, b := DeviceID("/vol5/1000/kanjia"), DeviceID("/vol5/1000/kanjia")
	if a != b {
		t.Fatalf("device id must be stable: %q vs %q", a, b)
	}
	if len(a) != len("kanjia-")+20 {
		t.Fatalf("unexpected length %d", len(a))
	}
	if DeviceID("/other") == a {
		t.Fatal("different seeds must produce different ids")
	}
}

func TestTokenExpiry(t *testing.T) {
	base := time.Unix(1_800_000_000, 0)
	tok := Token{ObtainedAt: base, ExpiresIn: 259200}
	if got := tok.ExpiresAt(); !got.Equal(base.Add(72 * time.Hour)) {
		t.Fatalf("expiry = %v", got)
	}
	fallback := Token{ObtainedAt: base}
	if got := fallback.ExpiresAt(); !got.Equal(base.Add(72 * time.Hour)) {
		t.Fatalf("fallback expiry = %v", got)
	}
}

func TestTruncate(t *testing.T) {
	if truncate("abcdef", 3) != "abc…" {
		t.Fatal("truncate keeps a prefix and a marker")
	}
	if truncate("ab", 3) != "ab" {
		t.Fatal("short strings pass through")
	}
}
