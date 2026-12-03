package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

// handleWebRTC answers a WHEP-style offer with an SDP answer. The body is the
// raw offer (application/sdp or text/plain) or {"sdp": "..."}; the response is
// the answer as application/sdp.
func (s *Server) handleWebRTC(w http.ResponseWriter, r *http.Request) {
	lens := r.PathValue("lens")
	if lens == "" {
		writeErr(w, errors.New("lens is required"))
		return
	}
	if s.d.Live == nil {
		writeErr(w, errors.New("runtime is not available"))
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 256<<10))
	if err != nil {
		writeErr(w, err)
		return
	}
	offer := strings.TrimSpace(string(body))
	if strings.HasPrefix(offer, "{") {
		var payload struct {
			SDP string `json:"sdp"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			writeErr(w, err)
			return
		}
		offer = strings.TrimSpace(payload.SDP)
	}
	if offer == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok": false, "error": "请求体要带上 SDP offer", "code": "offer_required",
		})
		return
	}

	// Height is only a hint for the HEVC path (an H.264 source is copied
	// untouched). 720 keeps the transcoded stream cheap on a NAS CPU.
	answer, err := s.d.Live.WebRTCAnswer(r.Context(), lens, offer, 720)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok": false, "error": "建立 WebRTC 会话失败：" + err.Error(), "code": "webrtc_failed",
		})
		return
	}

	// No auditor entry: one viewer opening one stream is not an admin action.
	w.Header().Set("Content-Type", "application/sdp")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write([]byte(answer))
}

// handleWebRTCViewers reports how many WebRTC viewers are attached per lens.
func (s *Server) handleWebRTCViewers(w http.ResponseWriter, r *http.Request) {
	out := map[string]int{}
	if s.d.Live != nil {
		if v := s.d.Live.WebRTCViewers(); v != nil {
			out = v
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "viewers": out})
}
