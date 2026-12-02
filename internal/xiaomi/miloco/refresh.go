// Package miloco refreshes Xiaomi MIoT OAuth2 tokens for the camera SDK.
//
// The access token handed to libmiot_camera_lite lives for 72 hours and the
// library offers no way to renew it, so the NVR has to do it: a refresh_token
// (obtained once from the Xiaomi account flow) can be exchanged for a new
// access/refresh pair at any time. This is the same endpoint the official
// miloco SDK uses (mico/api/v2/oauth/get_token with a refresh_token payload).
package miloco

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const (
	// ClientID is the public OAuth client id of the Mi Home / miloco app.
	ClientID = "2882303761520431603"
	// Host is the mainland China OAuth host.
	Host = "mico.api.mijia.tech"
	// RedirectURI must match one of the redirect URIs registered for ClientID.
	RedirectURI = "https://mico.api.mijia.tech/login_redirect"
	// UserAgent mirrors the official client; the endpoint rejects unknown agents.
	UserAgent = "mico/docker"
	// DefaultLifetime is the nominal validity of a fresh access token (72h).
	DefaultLifetime = 72 * time.Hour
)

// Token is a refreshed OAuth2 credential set.
type Token struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    int
	ObtainedAt   time.Time
}

// ExpiresAt returns the moment the access token stops working.
func (t Token) ExpiresAt() time.Time {
	life := time.Duration(t.ExpiresIn) * time.Second
	if life <= 0 {
		life = DefaultLifetime
	}
	return t.ObtainedAt.Add(life)
}

type tokenResponse struct {
	Code   int    `json:"code"`
	Msg    string `json:"message"`
	Result struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	} `json:"result"`
}

// Refresh exchanges refreshToken for a new access token.
func Refresh(ctx context.Context, c *http.Client, refreshToken string) (Token, error) {
	return refreshAt(ctx, c, "https://"+Host, refreshToken, "")
}

// RefreshDevice is Refresh with the device identity the token was minted for.
// Xiaomi binds the pair to that id; sending a different one answers 96009.
func RefreshDevice(ctx context.Context, c *http.Client, refreshToken, deviceID string) (Token, error) {
	return refreshAt(ctx, c, "https://"+Host, refreshToken, deviceID)
}

// refreshAt is Refresh with an explicit base URL, so tests can point it at a
// local server.
func refreshAt(ctx context.Context, c *http.Client, base, refreshToken, deviceID string) (Token, error) {
	if refreshToken == "" {
		return Token{}, fmt.Errorf("miloco: empty refresh token")
	}
	if c == nil {
		c = &http.Client{Timeout: 20 * time.Second}
	}
	fields := map[string]string{
		"client_id":     ClientID,
		"redirect_uri":  RedirectURI,
		"refresh_token": refreshToken,
	}
	if deviceID != "" {
		fields["device_id"] = deviceID
	}
	payload, err := json.Marshal(fields)
	if err != nil {
		return Token{}, fmt.Errorf("miloco: encode payload: %w", err)
	}
	q := url.Values{}
	q.Set("data", string(payload))
	endpoint := base + "/app/v2/mico/oauth/get_token?" + q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Token{}, fmt.Errorf("miloco: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", UserAgent)

	resp, err := c.Do(req)
	if err != nil {
		return Token{}, fmt.Errorf("miloco: refresh request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Token{}, fmt.Errorf("miloco: read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return Token{}, fmt.Errorf("miloco: refresh http %d: %s", resp.StatusCode, truncate(body, 200))
	}
	var parsed tokenResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return Token{}, fmt.Errorf("miloco: decode response: %w", err)
	}
	if parsed.Code != 0 {
		return Token{}, fmt.Errorf("miloco: refresh rejected code=%d msg=%s", parsed.Code, parsed.Msg)
	}
	if parsed.Result.AccessToken == "" {
		return Token{}, fmt.Errorf("miloco: empty access token in response")
	}
	out := Token{
		AccessToken:  parsed.Result.AccessToken,
		RefreshToken: parsed.Result.RefreshToken,
		ExpiresIn:    parsed.Result.ExpiresIn,
		ObtainedAt:   time.Now(),
	}
	if out.RefreshToken == "" {
		// Xiaomi sometimes returns the same refresh token; keep the old one.
		out.RefreshToken = refreshToken
	}
	return out, nil
}

func truncate(b []byte, n int) string {
	if len(b) <= n {
		return string(b)
	}
	return string(b[:n]) + "…"
}
