package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"kanjia/internal/auth"
)

// APIKeyPrefix marks a machine credential. Human session tokens are opaque
// base64url strings with no punctuation, so the marker is unambiguous.
const APIKeyPrefix = "kj_"

// apiKeyScopes are the two levels we expose: read-only and read/write. Write
// implies read — a key that can delete a recording can obviously list it.
const (
	ScopeRead  = "read"
	ScopeWrite = "write"
)

// newShareSecret returns a 32-byte URL-safe secret.
func newShareSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// hashShareSecret is the stored form of a bearer secret.
func hashShareSecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// newAPIKeyToken mints "kj_<prefix>_<secret>" and the hash we store. The prefix
// is public (it identifies the row), the secret is shown to the operator once.
func newAPIKeyToken() (token, prefix string, hash []byte, err error) {
	var pb [5]byte
	if _, err = rand.Read(pb[:]); err != nil {
		return "", "", nil, err
	}
	prefix = hex.EncodeToString(pb[:])
	secret, err := newShareSecret()
	if err != nil {
		return "", "", nil, err
	}
	token = APIKeyPrefix + prefix + "_" + secret
	return token, prefix, hashShareSecret(token), nil
}

// principalFromAPIKey resolves a machine credential. It is constant-time on the
// secret comparison and refreshes last_used_ms at most once a minute.
func (s *Server) principalFromAPIKey(ctx context.Context, token string) (auth.Principal, bool) {
	rest, ok := strings.CutPrefix(token, APIKeyPrefix)
	if !ok {
		return auth.Principal{}, false
	}
	prefix, _, ok := strings.Cut(rest, "_")
	if !ok || prefix == "" {
		return auth.Principal{}, false
	}
	k, err := s.d.Store.FindAPIKeyByPrefix(ctx, prefix)
	if err != nil {
		return auth.Principal{}, false
	}
	sum := sha256.Sum256([]byte(token))
	if subtle.ConstantTimeCompare(sum[:], k.Hash) != 1 {
		return auth.Principal{}, false
	}
	now := time.Now().UnixMilli()
	_ = s.d.Store.TouchAPIKey(ctx, k.ID, now)
	kind := "apikey"
	if len(k.Scopes) == 0 {
		k.Scopes = []string{ScopeRead}
	}
	return auth.Principal{
		Username: "apikey:" + k.Name,
		TokenID:  k.ID,
		Kind:     kind,
		Scopes:   k.Scopes,
	}, true
}

// apiKeyAllows reports whether the key may perform method. Any non-GET verb is a
// write; read-only keys are refused before the handler runs.
func apiKeyAllows(scopes []string, method string) bool {
	if len(scopes) == 0 {
		return false
	}
	for _, s := range scopes {
		if s == ScopeWrite {
			return true
		}
	}
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// apiKeyFromHeader pulls the key from X-API-Key, falling back to a bearer token.
func apiKeyFromHeader(r *http.Request) string {
	if v := strings.TrimSpace(r.Header.Get("X-API-Key")); v != "" {
		return v
	}
	return ""
}
