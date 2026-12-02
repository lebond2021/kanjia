package httpapi

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"kanjia/internal/face"
	"kanjia/internal/store"
)

// loginReady logs in and clears the bootstrap password gate so other endpoints
// are reachable.
func (h *harness) loginReady(t *testing.T) string {
	t.Helper()
	const newPass = "kanjia-test-password-2"
	_, body := h.do(t, http.MethodPost, "/api/auth/login", "", map[string]string{
		"username": "admin", "password": testPassword,
	})
	token, _ := body["token"].(string)
	if token == "" {
		t.Fatalf("login failed: %v", body)
	}
	res, body := h.do(t, http.MethodPost, "/api/auth/password", token, map[string]string{
		"old": testPassword, "new": newPass,
	})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("password change: %d %v", res.StatusCode, body)
	}
	_, body = h.do(t, http.MethodPost, "/api/auth/login", "", map[string]string{
		"username": "admin", "password": newPass,
	})
	token, _ = body["token"].(string)
	if token == "" {
		t.Fatalf("second login failed: %v", body)
	}
	return token
}

func TestFaceCandidatePickAndEnroll(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	token := h.loginReady(t)

	// A person to enroll into.
	res, body := h.do(t, http.MethodPost, "/api/persons", token, map[string]string{"name": "张三"})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("create person: %d %v", res.StatusCode, body)
	}
	person, _ := body["person"].(map[string]any)
	personID, _ := person["id"].(float64)
	if personID == 0 {
		t.Fatalf("no person id in %v", body)
	}

	// A crop on disk plus one candidate row, as recognizeEvent would leave.
	dir := filepath.Join(h.cfg.DataDir, "faces")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	crop := filepath.Join(dir, "e1-0.jpg")
	if err := os.WriteFile(crop, []byte{0xff, 0xd8, 0xff, 0xd9}, 0o644); err != nil {
		t.Fatal(err)
	}
	vec := make([]float32, 128)
	for i := range vec {
		vec[i] = 0.25
	}
	candID, err := h.st.InsertFaceCandidate(ctx, store.FaceCandidate{
		EventID: 1, LensID: "cam#1", ThumbPath: crop, Vec: face.EncodeVec(vec), Score: 0.93,
	})
	if err != nil {
		t.Fatalf("insert candidate: %v", err)
	}

	res, body = h.do(t, http.MethodGet, "/api/faces/candidates?scope=unknown", token, nil)
	if res.StatusCode != http.StatusOK || body["count"] != float64(1) {
		t.Fatalf("list candidates: %d %v", res.StatusCode, body)
	}
	first := body["candidates"].([]any)[0].(map[string]any)
	wantThumb := "/api/faces/candidates/" + strconv.FormatInt(candID, 10) + "/thumb"
	if first["thumb"] != wantThumb || first["event_id"] != float64(1) {
		t.Fatalf("unexpected candidate view: %v", first)
	}

	// Thumb endpoint must serve the crop through auth.
	req, _ := http.NewRequest(http.MethodGet, h.srv.URL+wantThumb, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	thumbRes, err := h.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	thumbRes.Body.Close()
	if thumbRes.StatusCode != http.StatusOK || thumbRes.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("thumb: %d %v", thumbRes.StatusCode, thumbRes.Header)
	}

	// Enrol from the picked candidate: no second detection pass.
	personPath := "/api/persons/" + strconv.FormatInt(int64(personID), 10) + "/faces"
	res, body = h.do(t, http.MethodPost, personPath, token, map[string]any{"candidate_id": candID})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("enroll from candidate: %d %v", res.StatusCode, body)
	}
	got, err := h.st.GetFaceCandidate(ctx, candID)
	if err != nil || got.PersonID != int64(personID) || got.Name != "张三" {
		t.Fatalf("candidate not marked: %+v %v", got, err)
	}
	faces, err := h.st.ListFaces(ctx, int64(personID))
	if err != nil || len(faces) != 1 {
		t.Fatalf("faces after enroll: %v %v", faces, err)
	}

	// It is now named, so the default picker scope hides it but "all" shows it.
	_, body = h.do(t, http.MethodGet, "/api/faces/candidates?scope=unknown", token, nil)
	if body["count"] != float64(0) {
		t.Fatalf("named candidate should leave unknown scope: %v", body)
	}
	_, body = h.do(t, http.MethodGet, "/api/faces/candidates?scope=all", token, nil)
	if body["count"] != float64(1) {
		t.Fatalf("all scope: %v", body)
	}

	candPath := "/api/faces/candidates/" + strconv.FormatInt(candID, 10)
	res, body = h.do(t, http.MethodDelete, candPath, token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("delete: %d %v", res.StatusCode, body)
	}
	res, _ = h.do(t, http.MethodDelete, candPath, token, nil)
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("second delete: %d", res.StatusCode)
	}
}

func TestFaceCandidateEnrollRejectsUnknownID(t *testing.T) {
	h := newHarness(t)
	token := h.loginReady(t)
	res, body := h.do(t, http.MethodPost, "/api/persons", token, map[string]string{"name": "李四"})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("create person: %d %v", res.StatusCode, body)
	}
	person := body["person"].(map[string]any)
	id := int64(person["id"].(float64))
	res, body = h.do(t, http.MethodPost,
		"/api/persons/"+strconv.FormatInt(id, 10)+"/faces", token,
		map[string]any{"candidate_id": 9999})
	if res.StatusCode != http.StatusNotFound || body["error"] != "not_found" {
		t.Fatalf("unknown candidate: %d %v", res.StatusCode, body)
	}
}
