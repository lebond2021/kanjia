package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"kanjia/internal/runtime"
	"kanjia/internal/store"
	"kanjia/internal/xiaomi/miotspec"
)

// importMaxItems caps one import call. Cameras come in ones and twos; a bigger
// number here would only make a stuck request slower to fail.
const importMaxItems = 8

// handleXiaomiDevices lists what the signed-in Xiaomi account can see, so the
// UI can offer cameras by name instead of asking people to copy a did out of
// the Mi Home app.
func (s *Server) handleXiaomiDevices(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		writeErr(w, errBadGateway("runtime is not running"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	devices, err := s.d.Live.XiaomiDevices(ctx)
	if err != nil {
		if errors.Is(err, miotspec.ErrAuth) {
			writeErr(w, apiError{Status: http.StatusBadRequest, Code: "xiaomi_auth", Msg: "小米账号凭据缺失或已失效，先在系统页重新登录"})
			return
		}
		writeErr(w, errBadGateway("cannot read the account: "+err.Error()))
		return
	}
	if devices == nil {
		devices = []runtime.XiaomiDevice{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "devices": devices, "count": len(devices)})
}

type importItem struct {
	DID   string `json:"did"`
	Name  string `json:"name"`
	Model string `json:"model"`
	// Mode is what the user picked in the picker: "record" runs the full
	// pipeline (record + motion + AI), "live" is watch-only.
	Mode string `json:"mode"`
}

type importPayload struct {
	Items []importItem `json:"items"`
}

// handleImportCameras adds several camera channels in one call. Doing it in one
// request matters: the picker has to report one result ("added 3, 1 already
// here") rather than five toasts, and the runtime should reload once.
func (s *Server) handleImportCameras(w http.ResponseWriter, r *http.Request) {
	var p importPayload
	if err := decodeJSON(w, r, &p); err != nil {
		writeErr(w, err)
		return
	}
	if len(p.Items) == 0 {
		writeErr(w, errBadRequest("items is required"))
		return
	}
	if len(p.Items) > importMaxItems {
		writeErr(w, errBadRequest(fmt.Sprintf("at most %d cameras per call", importMaxItems)))
		return
	}

	cams, err := s.d.Store.ListCameras(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	byDID := make(map[string]bool, len(cams))
	for _, c := range cams {
		if c.DID != "" {
			byDID[c.DID] = true
		}
	}

	added := make([]store.Camera, 0, len(p.Items))
	skipped := make([]string, 0)
	for _, it := range p.Items {
		did := strings.TrimSpace(it.DID)
		mode := strings.TrimSpace(it.Mode)
		if did == "" {
			writeErr(w, errBadRequest("each item needs a did"))
			return
		}
		if mode == "" {
			mode = "record"
		}
		if mode != "record" && mode != "live" {
			writeErr(w, errBadRequest("mode must be record or live"))
			return
		}
		if byDID[did] {
			skipped = append(skipped, did)
			continue
		}
		name := strings.TrimSpace(it.Name)
		if name == "" {
			name = "小米摄像头"
		}
		full := mode == "record"
		cam := store.Camera{
			ID:       newID(),
			Name:     name,
			Model:    it.Model,
			DID:      did,
			Source:   store.CameraSourceAuto,
			Channels: 1,
			Enabled:  true,
		}
		if err := s.d.Store.PutCamera(r.Context(), cam); err != nil {
			writeErr(w, err)
			return
		}
		lens := store.Lens{
			ID:       cam.ID + "#1",
			CameraID: cam.ID,
			Channel:  1,
			Role:     roleFor(1),
			Name:     name,
			Quality:  3,
			// Live-only means exactly this pair: no recorder, and no motion or
			// AI work (lensPipeline starts with lens.Detect).
			Record:  full,
			Detect:  full,
			Enabled: true,
		}
		if err := s.d.Store.PutLens(r.Context(), lens); err != nil {
			// Do not leave a camera behind with no channel: it would spin in
			// the connect loop and show up in the list as a dead entry.
			_ = s.d.Store.DeleteCamera(r.Context(), cam.ID)
			writeErr(w, err)
			return
		}
		byDID[did] = true
		added = append(added, cam)
	}

	_ = s.d.Store.Audit(r.Context(), "admin", "camera.import",
		fmt.Sprintf("added=%d skipped=%d", len(added), len(skipped)),
		clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	s.reload(r.Context())
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":      true,
		"added":   added,
		"skipped": skipped,
		"count":   len(added),
	})
}
