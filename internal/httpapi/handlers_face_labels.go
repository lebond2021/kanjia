// Package httpapi: the operator's verdict on a single face candidate.
package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// handleFaceLabel records what the operator says about one candidate.
// person_id 0 means "nobody in the library", which is the negative sample the
// threshold sweep needs; a positive id enrols the face as well.
func (s *Server) handleFaceLabel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CandidateID int64 `json:"candidate_id"`
		PersonID    int64 `json:"person_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_json", "message": err.Error()})
		return
	}
	if body.CandidateID <= 0 || body.PersonID < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_label", "message": "candidate_id 必填，person_id 为 0 或人物 id"})
		return
	}
	if s.d.Live == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "runtime_unavailable", "message": "识别器没启动"})
		return
	}
	if err := s.d.Live.LabelCandidate(r.Context(), body.CandidateID, body.PersonID); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "label_failed", "message": err.Error()})
		return
	}
	what := "faces.label.negative"
	if body.PersonID > 0 {
		what = "faces.label.positive"
	}
	_ = s.d.Store.Audit(r.Context(), "admin", what, strconv.FormatInt(body.CandidateID, 10),
		clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
