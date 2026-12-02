package miloco

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRefreshSuccess(t *testing.T) {
	var gotPath, gotData, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotData = r.URL.Query().Get("data")
		gotUA = r.Header.Get("User-Agent")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"result": map[string]any{
				"access_token":  "new-access",
				"refresh_token": "new-refresh",
				"expires_in":    259200,
			},
		})
	}))
	defer srv.Close()

	tok, err := refreshAt(context.Background(), srv.Client(), srv.URL, "old-refresh", "")
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if gotPath != "/app/v2/mico/oauth/get_token" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotUA != UserAgent {
		t.Fatalf("ua = %q", gotUA)
	}
	var payload map[string]string
	if err := json.Unmarshal([]byte(gotData), &payload); err != nil {
		t.Fatalf("data param is not json: %v", err)
	}
	if payload["refresh_token"] != "old-refresh" || payload["client_id"] != ClientID || payload["redirect_uri"] != RedirectURI {
		t.Fatalf("payload = %v", payload)
	}
	if tok.AccessToken != "new-access" || tok.RefreshToken != "new-refresh" {
		t.Fatalf("token = %+v", tok)
	}
	if d := time.Until(tok.ExpiresAt()); d < 71*time.Hour || d > 73*time.Hour {
		t.Fatalf("expiry = %v", d)
	}
}

func TestRefreshKeepsOldRefreshToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"result":{"access_token":"a","expires_in":60}}`))
	}))
	defer srv.Close()
	tok, err := refreshAt(context.Background(), srv.Client(), srv.URL, "keep-me", "")
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if tok.RefreshToken != "keep-me" {
		t.Fatalf("refresh token = %q", tok.RefreshToken)
	}
	if d := time.Until(tok.ExpiresAt()); d > time.Minute+time.Second {
		t.Fatalf("expiry = %v", d)
	}
}

func TestRefreshRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":96001,"message":"invalid refresh token"}`))
	}))
	defer srv.Close()
	if _, err := refreshAt(context.Background(), srv.Client(), srv.URL, "bad", ""); err == nil {
		t.Fatal("expected error for rejected refresh")
	}
}

func TestRefreshHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("upstream down"))
	}))
	defer srv.Close()
	if _, err := refreshAt(context.Background(), srv.Client(), srv.URL, "x", ""); err == nil {
		t.Fatal("expected error for 502")
	}
}

func TestRefreshEmptyToken(t *testing.T) {
	if _, err := Refresh(context.Background(), nil, ""); err == nil {
		t.Fatal("expected error for empty refresh token")
	}
}
