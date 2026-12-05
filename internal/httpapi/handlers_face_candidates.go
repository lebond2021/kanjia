package httpapi

import (
	"errors"
	"net/http"
	"os"
	"strconv"

	"kanjia/internal/store"
)

// candidateView is what the picker renders: a crop URL plus enough context to
// tell two faces from the same doorway apart.
type candidateView struct {
	ID        int64   `json:"id"`
	EventID   int64   `json:"event_id"`
	LensID    string  `json:"lens_id"`
	Score     float64 `json:"score"`
	Quality   float64 `json:"quality"`
	State     string  `json:"state"`
	PersonID  int64   `json:"person_id"`
	Name      string  `json:"name"`
	CreatedAt int64   `json:"created_at"`
	Seen      int     `json:"seen"`
	Thumb     string  `json:"thumb"`
}

func (s *Server) handleListFaceCandidates(w http.ResponseWriter, r *http.Request) {
	limit := 24
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	onlyUnknown := r.URL.Query().Get("scope") != "all"
	sort := r.URL.Query().Get("sort")
	list, err := s.d.Store.ListFaceCandidatesSorted(r.Context(), limit, onlyUnknown, sort)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "list_failed", "message": err.Error()})
		return
	}
	out := make([]candidateView, 0, len(list))
	for _, c := range list {
		out = append(out, candidateView{
			ID: c.ID, EventID: c.EventID, LensID: c.LensID, Score: c.Score,
			Quality: c.Quality, State: c.State,
			PersonID: c.PersonID, Name: c.Name, CreatedAt: c.CreatedAt, Seen: c.Seen,
			Thumb: "/api/faces/candidates/" + strconv.FormatInt(c.ID, 10) + "/thumb",
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"candidates": out, "count": len(out), "sort": sort})
}

func (s *Server) handleFaceCandidateThumb(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_id", "message": "候选编号无效"})
		return
	}
	c, err := s.d.Store.GetFaceCandidate(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && c.ThumbPath == "") {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "候选已过期"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "thumb_failed", "message": err.Error()})
		return
	}
	b, err := os.ReadFile(c.ThumbPath)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "缩略图已丢失"})
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = w.Write(b)
}

func (s *Server) handleDeleteFaceCandidate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_id", "message": "候选编号无效"})
		return
	}
	if err := s.d.Store.DeleteFaceCandidate(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "候选不存在"})
		return
	} else if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "delete_failed", "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": id})
}

// handleScanFaceCandidates backfills the picker from an event that was recorded
// before face detection was enabled. With no event_id it walks back from the
// newest events until one yields a face.
func (s *Server) handleScanFaceCandidates(w http.ResponseWriter, r *http.Request) {
	var p struct {
		EventID int64 `json:"event_id"`
	}
	if err := decodeJSON(w, r, &p); err != nil {
		return
	}
	if p.EventID > 0 {
		n, err := s.d.Live.ScanEventFaces(r.Context(), p.EventID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "scan_failed", "message": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "event_id": p.EventID, "stored": n})
		return
	}
	stored, scanned, err := s.d.Live.ScanRecentFaces(r.Context(), 8)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "scan_failed", "message": err.Error()})
		return
	}
	if stored == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "event_id": 0, "stored": 0, "scanned": scanned,
			"message": "最近的事件里没有找到清晰的人脸，等有人走近一点再试",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "event_id": 0, "stored": stored, "scanned": scanned})
}
