package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"kanjia/internal/store"
)

// login returns a usable session token for the bootstrapped admin account.
func (h *harness) login(t *testing.T) string {
	t.Helper()
	res, body := h.do(t, http.MethodPost, "/api/auth/login", "", map[string]string{
		"username": "admin", "password": testPassword,
	})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("login: %d %v", res.StatusCode, body)
	}
	token, _ := body["token"].(string)
	if token == "" {
		t.Fatal("login returned no token")
	}
	res, body = h.do(t, http.MethodPost, "/api/auth/password", token, map[string]string{
		"old": testPassword, "new": "a-new-longer-password",
	})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("change password: %d %v", res.StatusCode, body)
	}
	return token
}

func TestCameraCRUD(t *testing.T) {
	h := newHarness(t)
	token := h.login(t)

	res, body := h.do(t, http.MethodPost, "/api/cameras", token, map[string]any{
		"name": "yard", "model": "isa.camera.hlmax", "did": "1066217603", "host": "192.168.50.14", "channels": 2,
	})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create camera: %d %v", res.StatusCode, body)
	}
	camID, _ := body["id"].(string)
	if camID == "" {
		t.Fatalf("no id in %v", body)
	}

	res, body = h.do(t, http.MethodGet, "/api/cameras", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("list: %d %v", res.StatusCode, body)
	}
	cams, _ := body["cameras"].([]any)
	if len(cams) != 1 {
		t.Fatalf("expected one camera, got %v", body["cameras"])
	}
	first, _ := cams[0].(map[string]any)
	lenses, _ := first["lenses"].([]any)
	if len(lenses) != 2 {
		t.Fatalf("expected two lenses, got %v", first["lenses"])
	}
	lens1, _ := lenses[0].(map[string]any)
	if lens1["id"] != camID+"#1" {
		t.Fatalf("unexpected lens id: %v", lens1["id"])
	}

	// Recording switch flips through the store.
	res, body = h.do(t, http.MethodPatch, "/api/lenses/"+camID+"%231", token, map[string]any{"record": false})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("patch lens: %d %v", res.StatusCode, body)
	}
	if body["record"] != false {
		t.Fatalf("record flag not applied: %v", body)
	}

	res, body = h.do(t, http.MethodPatch, "/api/cameras/"+camID, token, map[string]any{"enabled": false})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("update camera: %d %v", res.StatusCode, body)
	}
	if body["enabled"] != false {
		t.Fatalf("enabled flag not applied: %v", body)
	}

	// transport picks the network path; it defaults to auto and rejects anything
	// that is not one of the three known values.
	if body["transport"] != store.CameraTransportAuto {
		t.Fatalf("transport default = %v, want auto", body["transport"])
	}
	res, body = h.do(t, http.MethodPatch, "/api/cameras/"+camID, token, map[string]any{"transport": "wan"})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("set transport: %d %v", res.StatusCode, body)
	}
	if body["transport"] != store.CameraTransportWAN {
		t.Fatalf("transport not applied: %v", body["transport"])
	}
	res, body = h.do(t, http.MethodPatch, "/api/cameras/"+camID, token, map[string]any{"transport": "carrier-pigeon"})
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad transport accepted: %d %v", res.StatusCode, body)
	}

	res, body = h.do(t, http.MethodDelete, "/api/cameras/"+camID, token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("delete camera: %d %v", res.StatusCode, body)
	}
	if _, err := h.st.GetCamera(t.Context(), camID); err != store.ErrNotFound {
		t.Fatalf("camera still present: %v", err)
	}
}

func TestCameraValidation(t *testing.T) {
	h := newHarness(t)
	token := h.login(t)

	res, body := h.do(t, http.MethodPost, "/api/cameras", token, map[string]any{"name": "x"})
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing did: %d %v", res.StatusCode, body)
	}
	res, body = h.do(t, http.MethodPost, "/api/cameras", token, map[string]any{
		"name": "x", "did": "1", "channels": 9,
	})
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad channels: %d %v", res.StatusCode, body)
	}
	res, body = h.do(t, http.MethodPost, "/api/system/xiaomi", token, map[string]any{"token": "short"})
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("short token: %d %v", res.StatusCode, body)
	}
	res, body = h.do(t, http.MethodPost, "/api/system/xiaomi", token, map[string]any{
		"token": "0123456789012345678901234567890123456789",
	})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("set token: %d %v", res.StatusCode, body)
	}
	if v, ok, _ := h.st.Setting(t.Context(), "xiaomi.token"); !ok || len(v) != 40 {
		t.Fatalf("token not stored: %q %v", v, ok)
	}
}

func TestRecordingsAndMedia(t *testing.T) {
	h := newHarness(t)
	token := h.login(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "seg.mp4")
	payload := []byte("\x00\x00\x00\x20ftypisom\x00\x00\x02\x00isomiso2")
	if err := os.WriteFile(path, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	id, err := h.st.InsertSegment(t.Context(), store.Segment{
		LensID: "cam1#1", Path: path, StartMS: 1_700_000_000_000, EndMS: 1_700_000_010_000,
		Keyframes: []int64{0, 3350}, Bytes: int64(len(payload)), Codec: "h265", Width: 2560, Height: 1440, Closed: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	res, body := h.do(t, http.MethodGet, "/api/recordings?lens=cam1%231", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("list recordings: %d %v", res.StatusCode, body)
	}
	segs, _ := body["segments"].([]any)
	if len(segs) != 1 {
		t.Fatalf("expected one segment: %v", body)
	}

	res, body = h.do(t, http.MethodGet, "/api/timeline?lens=cam1%231", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("timeline: %d %v", res.StatusCode, body)
	}
	spans, _ := body["spans"].([]any)
	if len(spans) != 1 {
		t.Fatalf("expected one span: %v", body)
	}

	// media serves bytes and honours Range
	req, err := http.NewRequest(http.MethodGet, h.srv.URL+"/media/"+itoa(id), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Range", "bytes=0-7")
	resp, err := h.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("range request: %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "video/mp4" {
		t.Fatalf("content type: %q", ct)
	}

	// ?t= works for <video> elements that cannot set headers
	resp2, err := h.srv.Client().Get(h.srv.URL + "/media/" + itoa(id) + "?t=" + token)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("token media: %d", resp2.StatusCode)
	}

	res, body = h.do(t, http.MethodDelete, "/api/recordings/"+itoa(id), token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("delete recording: %d %v", res.StatusCode, body)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file should be gone: %v", err)
	}
}

// Deleting a camera is the only path that can end its alerts: the alert loop
// only walks cameras that still exist, so before this an open row stayed open
// forever (KJ-R09-002). The delete has to close the camera's own alert and the
// recording-gap alert of every lens it owned, and leave other subjects alone.
func TestDeleteCameraResolvesItsAlerts(t *testing.T) {
	h := newHarness(t)
	token := h.login(t)
	ctx := t.Context()

	res, body := h.do(t, http.MethodPost, "/api/cameras", token, map[string]any{
		"name": "yard", "model": "isa.camera.hlmax", "did": "1066217603", "channels": 2,
	})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create camera: %d %v", res.StatusCode, body)
	}
	camID, _ := body["id"].(string)
	if camID == "" {
		t.Fatalf("no id in %v", body)
	}
	lensID := camID + "#1"

	offline, _, err := h.st.RaiseAlert(ctx, store.Alert{
		Kind: "camera_offline", Subject: camID, Detail: "offline", FirstMS: 1000, LastMS: 4000,
	})
	if err != nil {
		t.Fatalf("raise offline: %v", err)
	}
	// Fold one more raise in so a count of 2 proves the history survived.
	if _, _, err := h.st.RaiseAlert(ctx, store.Alert{
		Kind: "camera_offline", Subject: camID, Detail: "offline", LastMS: 5000,
	}); err != nil {
		t.Fatalf("raise offline twice: %v", err)
	}
	gap, _, err := h.st.RaiseAlert(ctx, store.Alert{
		Kind: "record_gap", Subject: lensID, Detail: "no video", FirstMS: 2000, LastMS: 6000,
	})
	if err != nil {
		t.Fatalf("raise lens gap: %v", err)
	}
	other, _, err := h.st.RaiseAlert(ctx, store.Alert{
		Kind: "camera_offline", Subject: "cam-other", Detail: "offline but present", LastMS: 3000,
	})
	if err != nil {
		t.Fatalf("raise other: %v", err)
	}

	res, body = h.do(t, http.MethodDelete, "/api/cameras/"+camID, token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("delete camera: %d %v", res.StatusCode, body)
	}

	all, err := h.st.ListAlerts(ctx, store.AlertFilter{})
	if err != nil {
		t.Fatalf("list alerts: %v", err)
	}
	byID := map[int64]store.Alert{}
	for _, a := range all {
		byID[a.ID] = a
	}
	if len(all) != 3 {
		t.Fatalf("expected the three alerts to stay as history, got %d: %+v", len(all), all)
	}
	for name, a := range map[string]store.Alert{"camera": offline, "lens": gap} {
		got := byID[a.ID]
		if got.ResolvedMS == 0 {
			t.Errorf("%s alert still open: %+v", name, got)
			continue
		}
		if got.ResolvedNote != "subject_deleted" {
			t.Errorf("%s alert note = %q, want subject_deleted", name, got.ResolvedNote)
		}
	}
	if got := byID[offline.ID]; got.FirstMS != 1000 || got.Count != 2 {
		t.Errorf("camera alert history changed: %+v", got)
	}
	if got := byID[other.ID]; got.ResolvedMS != 0 || got.ResolvedNote != "" {
		t.Errorf("another camera's alert was touched: %+v", got)
	}
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
