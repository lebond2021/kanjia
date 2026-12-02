package httpapi

import (
	"encoding/base64"
	"net/http"

	"kanjia/internal/ai"
	"kanjia/internal/runtime"
)

// handleAIStatus reports the detector configuration, the ONNX Runtime version
// and per-lens progress.
func (s *Server) handleAIStatus(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
		return
	}
	writeJSON(w, http.StatusOK, s.d.Live.AIStatus())
}

// aiTestPayload names the lens the self-test should look at.
type aiTestPayload struct {
	Lens string `json:"lens"`
}

// handleAITest runs one real inference against the newest buffered frame and
// returns the boxes, the latency and a JPEG with the boxes burned in. It exists
// so "is the detector actually working?" is answerable from the UI instead of
// by tailing logs.
func (s *Server) handleAITest(w http.ResponseWriter, r *http.Request) {
	var body aiTestPayload
	if err := decodeJSON(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	if body.Lens == "" {
		writeErr(w, errBadRequest("lens is required"))
		return
	}
	if s.d.Live == nil {
		writeErr(w, errBadRequest("AI 检测未启用"))
		return
	}
	dets, jpg, ms, err := s.d.Live.DetectPreview(r.Context(), body.Lens)
	if err != nil {
		switch {
		case err == runtime.ErrNoFrame:
			writeErr(w, &apiError{Status: http.StatusConflict, Code: "no_frame", Msg: err.Error()})
		case err == runtime.ErrAIUnavailable:
			writeErr(w, &apiError{Status: http.StatusBadRequest, Code: "ai_unavailable", Msg: err.Error()})
		default:
			writeErr(w, err)
		}
		return
	}
	out := map[string]any{
		"ok":         true,
		"ms":         ms,
		"detections": dets,
		"count":      len(dets),
		"classes":    ai.DefaultClasses(),
	}
	if len(jpg) > 0 {
		out["thumb"] = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpg)
	}
	writeJSON(w, http.StatusOK, out)
}
