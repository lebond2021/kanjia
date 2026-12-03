package httpapi

import (
	"net/http"
	"testing"
)

// loginAs signs in and returns the token. It fails the test on a non-200.
func loginAs(t *testing.T, h *harness, user, pass string) string {
	t.Helper()
	res, body := h.do(t, http.MethodPost, "/api/auth/login", "", map[string]string{
		"username": user, "password": pass,
	})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("login %s: %d %v", user, res.StatusCode, body)
	}
	token, _ := body["token"].(string)
	if token == "" {
		t.Fatalf("login %s returned no token: %v", user, body)
	}
	return token
}

func TestUserManagement(t *testing.T) {
	h := newHarness(t)
	admin := h.login(t)

	// The list works for an admin and reports who is asking.
	res, body := h.do(t, http.MethodGet, "/api/users", admin, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("list: %d %v", res.StatusCode, body)
	}
	if me, _ := body["me"].(string); me != "admin" {
		t.Fatalf("me=%v, want admin", body["me"])
	}
	if n, _ := body["count"].(float64); n < 1 {
		t.Fatalf("count=%v, want at least the admin", body["count"])
	}

	// Create a viewer.
	res, body = h.do(t, http.MethodPost, "/api/users", admin, map[string]string{
		"username": "gran", "password": "gran-seed-1234", "role": "viewer",
	})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %v", res.StatusCode, body)
	}
	created, _ := body["user"].(map[string]any)
	viewerID, _ := created["id"].(string)
	if viewerID == "" {
		t.Fatalf("no id in %v", body)
	}
	if role, _ := created["role"].(string); role != "viewer" {
		t.Fatalf("role=%v, want viewer", created["role"])
	}

	// Rejections: duplicate name, unknown role, short password.
	if res, body = h.do(t, http.MethodPost, "/api/users", admin, map[string]string{
		"username": "gran", "password": "gran-seed-1234", "role": "viewer",
	}); res.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate: %d %v", res.StatusCode, body)
	}
	if res, body = h.do(t, http.MethodPost, "/api/users", admin, map[string]string{
		"username": "uncle", "password": "gran-seed-1234", "role": "root",
	}); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad role: %d %v", res.StatusCode, body)
	}
	if res, body = h.do(t, http.MethodPost, "/api/users", admin, map[string]string{
		"username": "uncle", "password": "short", "role": "viewer",
	}); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("short password: %d %v", res.StatusCode, body)
	}

	// The new account must change its password first, then it can read but
	// not write.
	viewer := loginAs(t, h, "gran", "gran-seed-1234")
	res, body = h.do(t, http.MethodPost, "/api/auth/password", viewer, map[string]string{
		"old": "gran-seed-1234", "new": "viewer-pass-5678",
	})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("viewer password change: %d %v", res.StatusCode, body)
	}
	viewer = loginAs(t, h, "gran", "viewer-pass-5678")

	if res, body = h.do(t, http.MethodGet, "/api/events", viewer, nil); res.StatusCode != http.StatusOK {
		t.Fatalf("viewer read: %d %v", res.StatusCode, body)
	}
	if res, body = h.do(t, http.MethodGet, "/api/system/info", viewer, nil); res.StatusCode != http.StatusOK {
		t.Fatalf("viewer info: %d %v", res.StatusCode, body)
	}
	res, body = h.do(t, http.MethodPost, "/api/cameras", viewer, map[string]string{
		"name": "nope", "did": "x",
	})
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer write: %d %v", res.StatusCode, body)
	}
	if code, _ := body["code"].(string); code != "read_only" {
		t.Fatalf("viewer write code=%v, want read_only", body["code"])
	}
	if res, body = h.do(t, http.MethodGet, "/api/users", viewer, nil); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer list users: %d %v", res.StatusCode, body)
	}
	// A viewer may still log out.
	if res, body = h.do(t, http.MethodPost, "/api/auth/logout", viewer, nil); res.StatusCode != http.StatusOK {
		t.Fatalf("viewer logout: %d %v", res.StatusCode, body)
	}
	viewer = loginAs(t, h, "gran", "viewer-pass-5678")

	// The last admin cannot be demoted, and nobody can delete themselves.
	adminID := ""
	_, body = h.do(t, http.MethodGet, "/api/users", admin, nil)
	if list, ok := body["users"].([]any); ok {
		for _, it := range list {
			u, _ := it.(map[string]any)
			if name, _ := u["username"].(string); name == "admin" {
				adminID, _ = u["id"].(string)
			}
		}
	}
	if adminID == "" {
		t.Fatalf("admin row not found in %v", body["users"])
	}
	if res, body = h.do(t, http.MethodPatch, "/api/users/"+adminID, admin, map[string]string{"role": "viewer"}); res.StatusCode != http.StatusConflict {
		t.Fatalf("demote last admin: %d %v", res.StatusCode, body)
	}
	if res, body = h.do(t, http.MethodDelete, "/api/users/"+adminID, admin, nil); res.StatusCode != http.StatusConflict {
		t.Fatalf("delete self: %d %v", res.StatusCode, body)
	}

	// Deleting the viewer also kills its sessions.
	if res, body = h.do(t, http.MethodDelete, "/api/users/"+viewerID, admin, nil); res.StatusCode != http.StatusOK {
		t.Fatalf("delete viewer: %d %v", res.StatusCode, body)
	}
	if res, _ = h.do(t, http.MethodGet, "/api/events", viewer, nil); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("deleted viewer still authenticated: %d", res.StatusCode)
	}

	// An admin can be promoted and demoted while another admin remains.
	res, body = h.do(t, http.MethodPost, "/api/users", admin, map[string]string{
		"username": "uncle", "password": "uncle-seed-1234", "role": "admin",
	})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create second admin: %d %v", res.StatusCode, body)
	}
	if res, body = h.do(t, http.MethodPatch, "/api/users/"+adminID, admin, map[string]string{"role": "viewer"}); res.StatusCode != http.StatusOK {
		t.Fatalf("demote with a spare admin: %d %v", res.StatusCode, body)
	}
}
