package httpapi

import (
	"crypto/sha256"
	"net/http"
	"strings"
	"testing"
)

func TestNewAPIKeyTokenFormat(t *testing.T) {
	token, prefix, hash, err := newAPIKeyToken()
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if !strings.HasPrefix(token, APIKeyPrefix) {
		t.Fatalf("missing marker: %q", token)
	}
	rest := strings.TrimPrefix(token, APIKeyPrefix)
	gotPrefix, secret, ok := strings.Cut(rest, "_")
	if !ok || gotPrefix != prefix {
		t.Fatalf("prefix mismatch: token=%q prefix=%q", token, prefix)
	}
	if len(secret) < 32 {
		t.Fatalf("secret too short: %d", len(secret))
	}
	sum := sha256.Sum256([]byte(token))
	if string(sum[:]) != string(hash) {
		t.Fatalf("hash is not sha256(token)")
	}
	// Two mints must never collide.
	other, _, _, _ := newAPIKeyToken()
	if other == token {
		t.Fatalf("minted the same token twice")
	}
}

func TestAPIKeyAllows(t *testing.T) {
	read := []string{ScopeRead}
	write := []string{ScopeRead, ScopeWrite}
	cases := []struct {
		scopes []string
		method string
		want   bool
	}{
		{read, http.MethodGet, true},
		{read, http.MethodHead, true},
		{read, http.MethodPost, false},
		{read, http.MethodDelete, false},
		{write, http.MethodPost, true},
		{write, http.MethodDelete, true},
		{nil, http.MethodGet, false},
	}
	for _, c := range cases {
		if got := apiKeyAllows(c.scopes, c.method); got != c.want {
			t.Fatalf("apiKeyAllows(%v, %s) = %v, want %v", c.scopes, c.method, got, c.want)
		}
	}
}

func TestNormalizeScopes(t *testing.T) {
	out, msg := normalizeScopes(nil)
	if msg != "" || len(out) != 1 || out[0] != ScopeRead {
		t.Fatalf("default scope: %v %q", out, msg)
	}
	out, msg = normalizeScopes([]string{"READ", "write", "read", " write "})
	if msg != "" || len(out) != 2 || out[0] != ScopeRead || out[1] != ScopeWrite {
		t.Fatalf("dedupe: %v %q", out, msg)
	}
	if _, msg := normalizeScopes([]string{"admin"}); msg == "" {
		t.Fatalf("accepted an unknown scope")
	}
}

func TestRedactConfigYAML(t *testing.T) {
	in := strings.Join([]string{
		"http:",
		"  addr: \":8600\"",
		"xiaomi:",
		"  pass_token: \"abc123\"",
		"  user_id: 42",
		"notify:",
		"  webhook_secret: \"sesame\"",
		"  smtp_pass: \"\"",
	}, "\n")
	out := redactConfigYAML(in)
	if strings.Contains(out, "abc123") || strings.Contains(out, "sesame") {
		t.Fatalf("secret leaked:\n%s", out)
	}
	if !strings.Contains(out, `addr: ":8600"`) || !strings.Contains(out, "user_id: 42") {
		t.Fatalf("non-secret line damaged:\n%s", out)
	}
	// Indentation must survive: the YAML has to stay parseable.
	if !strings.Contains(out, "\n  pass_token: \"***\"") {
		t.Fatalf("indentation lost:\n%s", out)
	}
}

func TestShareSecretHashIsStable(t *testing.T) {
	a := hashShareSecret("hello")
	b := hashShareSecret("hello")
	if string(a) != string(b) || len(a) != sha256.Size {
		t.Fatalf("hash not stable")
	}
	if string(hashShareSecret("hello ")) == string(a) {
		t.Fatalf("hash ignores trailing space")
	}
}
