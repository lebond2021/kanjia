package httpapi

import (
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"kanjia/internal/face"
	"kanjia/internal/store"
)

type personPayload struct {
	Name string `json:"name"`
	Note string `json:"note"`
}

type faceSourcePayload struct {
	EventID     int64 `json:"event_id"`
	CandidateID int64 `json:"candidate_id"`
}

func (s *Server) handleListPersons(w http.ResponseWriter, r *http.Request) {
	people, err := s.d.Store.ListPersons(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "list persons failed", "message": err.Error()})
		return
	}
	if people == nil {
		people = []store.Person{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"persons": people, "count": len(people)})
}

func (s *Server) handleCreatePerson(w http.ResponseWriter, r *http.Request) {
	var p personPayload
	if err := decodeJSON(w, r, &p); err != nil {
		return
	}
	person, err := s.d.Store.CreatePerson(r.Context(), p.Name, p.Note)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_person", "message": err.Error()})
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "person.create", person.Name, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "person": person})
}

func (s *Server) handleUpdatePerson(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var p personPayload
	if err := decodeJSON(w, r, &p); err != nil {
		return
	}
	person, err := s.d.Store.UpdatePerson(r.Context(), id, p.Name, p.Note)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "人物不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_person", "message": err.Error()})
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "person.update", person.Name, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "person": person})
}

func (s *Server) handleDeletePerson(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.d.Store.DeletePerson(r.Context(), id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "delete_failed", "message": err.Error()})
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "person.delete", strconv.FormatInt(id, 10), clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": id})
}

func (s *Server) handleListPersonFaces(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	faces, err := s.d.Store.ListFaces(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "list_faces", "message": err.Error()})
		return
	}
	if faces == nil {
		faces = []store.FaceRecord{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"faces": faces, "count": len(faces)})
}

// handleAddPersonFace enrolls a face from one of three sources: an uploaded
// still (multipart "file"), {"candidate_id": N} — a face the detector already
// saw, which is the default path in the UI — or {"event_id": N} for an older
// event's thumbnail.
func (s *Server) handleAddPersonFace(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var p faceSourcePayload
		if err := decodeJSON(w, r, &p); err != nil {
			return
		}
		if p.CandidateID > 0 {
			s.enrollCandidate(w, r, id, p.CandidateID)
			return
		}
		if p.EventID <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "no_source", "message": "请选择一张已识别的人脸，或上传照片"})
			return
		}
		ev, err := s.d.Store.GetEvent(r.Context(), p.EventID)
		if err != nil || ev.ThumbPath == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "no_thumb", "message": "这个事件没有缩略图"})
			return
		}
		img, err := os.ReadFile(ev.ThumbPath)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "no_thumb", "message": "缩略图已丢失"})
			return
		}
		s.finishEnroll(w, r, id, img, "event")
		return
	}
	img, err := s.readFaceImage(w, r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "no_image", "message": err.Error()})
		return
	}
	s.finishEnroll(w, r, id, img, "upload")
}

// enrollCandidate reuses the embedding that was already computed when the
// event came in: no second detection pass, and the crop the operator picked is
// exactly the one stored with the face.
func (s *Server) enrollCandidate(w http.ResponseWriter, r *http.Request, personID, candidateID int64) {
	// With a runtime present the enrolment goes through it: that path can
	// re-embed a crop whose vector came from the previous model. Without one
	// (unit tests, stripped deployments) the stored vector is copied as is.
	if s.d.Live != nil {
		rec, err := s.d.Live.EnrollFromCandidate(r.Context(), candidateID, personID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "enroll_failed", "message": err.Error()})
			return
		}
		s.auditEnroll(r, personID)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "face": rec, "candidate_id": candidateID})
		return
	}
	cand, err := s.d.Store.GetFaceCandidate(r.Context(), candidateID)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "这张人脸已过期，换一张试试"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "candidate_failed", "message": err.Error()})
		return
	}
	vec, err := cand.CandidateVector()
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "bad_candidate", "message": "这张人脸的存证已损坏"})
		return
	}
	rec, err := s.d.Store.AddFace(r.Context(), personID, vec, cand.ThumbPath, "event")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "enroll_failed", "message": err.Error()})
		return
	}
	if p, err := s.d.Store.GetPerson(r.Context(), personID); err == nil {
		_ = s.d.Store.MarkFaceCandidatePerson(r.Context(), candidateID, personID, p.Name)
	}
	s.auditEnroll(r, personID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "face": rec, "candidate_id": candidateID})
}

// auditEnroll records one enrolment without failing the request over it.
func (s *Server) auditEnroll(r *http.Request, personID int64) {
	_ = s.d.Store.Audit(r.Context(), "admin", "person.face.add", strconv.FormatInt(personID, 10),
		clientIP(r, s.d.Cfg.HTTP.TrustProxy))
}

func (s *Server) finishEnroll(w http.ResponseWriter, r *http.Request, personID int64, img []byte, source string) {
	rec, err := s.d.Live.EnrollFace(r.Context(), personID, img, source)
	if errors.Is(err, face.ErrNoFace) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "no_face", "message": "这张照片里没有检测到可用的人脸"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "enroll_failed", "message": err.Error()})
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "person.face.add", strconv.FormatInt(personID, 10), clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "face": rec})
}

func (s *Server) handleDeletePersonFace(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	fid, err := strconv.ParseInt(r.PathValue("fid"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_id", "message": "人脸编号无效"})
		return
	}
	if err := s.d.Store.DeleteFace(r.Context(), id, fid); errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "人脸不存在"})
		return
	} else if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "delete_failed", "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": fid})
}

// handleFaceThumb serves the enrolled crop so the library shows who is enrolled
// without exposing absolute paths to the browser.
func (s *Server) handleFaceThumb(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	fid, err := strconv.ParseInt(r.PathValue("fid"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_id", "message": "人脸编号无效"})
		return
	}
	rec, err := s.d.Store.GetFace(r.Context(), id, fid)
	if errors.Is(err, store.ErrNotFound) || (err == nil && rec.ThumbPath == "") {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "人脸不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "thumb_failed", "message": err.Error()})
		return
	}
	b, err := os.ReadFile(rec.ThumbPath)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "缩略图已丢失"})
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = w.Write(b)
}

func (s *Server) handleFaceTest(w http.ResponseWriter, r *http.Request) {
	img, err := s.readFaceImage(w, r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "no_image", "message": err.Error()})
		return
	}
	probes, err := s.d.Live.TestFace(r.Context(), img)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "face_test_failed", "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "faces": probes, "count": len(probes)})
}

func (s *Server) handleFaceStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.d.Live.FaceStatus(r.Context()))
}

// readFaceImage pulls bytes from a multipart upload or an event thumbnail.
func (s *Server) readFaceImage(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(16 << 20); err != nil {
			return nil, errors.New("无法读取上传的文件")
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			return nil, errors.New("请选择一张图片")
		}
		defer f.Close()
		return io.ReadAll(io.LimitReader(f, 16<<20))
	}
	var p faceSourcePayload
	if err := decodeJSON(w, r, &p); err != nil {
		return nil, errors.New("缺少图片或事件编号")
	}
	if p.EventID <= 0 {
		return nil, errors.New("缺少图片或事件编号")
	}
	ev, err := s.d.Store.GetEvent(r.Context(), p.EventID)
	if err != nil {
		return nil, errors.New("事件不存在")
	}
	if ev.ThumbPath == "" {
		return nil, errors.New("这个事件没有缩略图")
	}
	return os.ReadFile(ev.ThumbPath)
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_id", "message": "编号无效"})
		return 0, false
	}
	return id, true
}
