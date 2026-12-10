package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"kanjia/internal/face"
)

// Person is a named identity in the local face library.
type Person struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Note      string `json:"note"`
	FaceCount int    `json:"face_count"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// FaceRecord is one enrolled face vector.
type FaceRecord struct {
	ID        int64     `json:"id"`
	PersonID  int64     `json:"person_id"`
	ThumbPath string    `json:"thumb_path,omitempty"`
	Source    string    `json:"source"`
	Model     string    `json:"model,omitempty"`
	CreatedAt int64     `json:"created_at"`
	Vec       []float32 `json:"-"`
}

// EventFace links a detected face in an event to a person (PersonID 0 means an
// unknown face, kept only for the UI badge).
type EventFace struct {
	EventID  int64   `json:"event_id"`
	PersonID int64   `json:"person_id"`
	Name     string  `json:"name"`
	Score    float64 `json:"score"`
}

// CreatePerson inserts a person and returns the new row.
func (s *Store) CreatePerson(ctx context.Context, name, note string) (Person, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Person{}, fmt.Errorf("store: person name is required")
	}
	ts := nowMS()
	res, err := s.exec(ctx,
		`INSERT INTO persons(name, note, created_at, updated_at) VALUES(?,?,?,?)`,
		name, note, ts, ts)
	if err != nil {
		return Person{}, fmt.Errorf("store: create person: %w", err)
	}
	id, _ := res.LastInsertId()
	return Person{ID: id, Name: name, Note: note, CreatedAt: ts, UpdatedAt: ts}, nil
}

// ListPersons returns every person with its enrolled face count.
func (s *Store) ListPersons(ctx context.Context) ([]Person, error) {
	rows, err := s.query(ctx, `
		SELECT p.id, p.name, p.note, p.created_at, p.updated_at,
		       (SELECT COUNT(*) FROM faces f WHERE f.person_id = p.id)
		FROM persons p ORDER BY p.name COLLATE NOCASE`)
	if err != nil {
		return nil, fmt.Errorf("store: list persons: %w", err)
	}
	defer rows.Close()
	var out []Person
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.ID, &p.Name, &p.Note, &p.CreatedAt, &p.UpdatedAt, &p.FaceCount); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetPerson loads one person.
func (s *Store) GetPerson(ctx context.Context, id int64) (Person, error) {
	var p Person
	err := s.db.QueryRowContext(ctx, `
		SELECT p.id, p.name, p.note, p.created_at, p.updated_at,
		       (SELECT COUNT(*) FROM faces f WHERE f.person_id = p.id)
		FROM persons p WHERE p.id = ?`, id).
		Scan(&p.ID, &p.Name, &p.Note, &p.CreatedAt, &p.UpdatedAt, &p.FaceCount)
	if err == sql.ErrNoRows {
		return Person{}, ErrNotFound
	}
	if err != nil {
		return Person{}, fmt.Errorf("store: get person: %w", err)
	}
	return p, nil
}

// UpdatePerson renames a person.
func (s *Store) UpdatePerson(ctx context.Context, id int64, name, note string) (Person, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Person{}, fmt.Errorf("store: person name is required")
	}
	res, err := s.exec(ctx, `UPDATE persons SET name = ?, note = ?, updated_at = ? WHERE id = ?`,
		name, note, nowMS(), id)
	if err != nil {
		return Person{}, fmt.Errorf("store: update person: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Person{}, ErrNotFound
	}
	return s.GetPerson(ctx, id)
}

// DeletePerson removes a person together with their faces and event links.
func (s *Store) DeletePerson(ctx context.Context, id int64) error {
	return s.writeTx(ctx, "delete person", func(tx *sql.Tx) error {
		for _, q := range []string{
			`DELETE FROM faces WHERE person_id = ?`,
			`DELETE FROM event_faces WHERE person_id = ?`,
			`DELETE FROM persons WHERE id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, id); err != nil {
				return fmt.Errorf("store: delete person: %w", err)
			}
		}
		return nil
	})
}

// AddFace stores one embedding for a person. The model name is derived from the
// vector width: a 128-d SFace vector and a 512-d ArcFace vector are not
// comparable, so matching only ever looks at one model at a time.
func (s *Store) AddFace(ctx context.Context, personID int64, vec []float32, thumbPath, source string) (FaceRecord, error) {
	model := ModelForDim(len(vec))
	if model == "" {
		return FaceRecord{}, fmt.Errorf("store: face vector must be 128 or 512-d, got %d", len(vec))
	}
	ts := nowMS()
	// The fingerprint is the file that is loaded right now, not the name: a
	// replacement model with the same output width produces a different space.
	fp := s.FaceModelFingerprint(model)
	res, err := s.exec(ctx,
		`INSERT INTO faces(person_id, vec, thumb_path, source, model, model_fp, created_at) VALUES(?,?,?,?,?,?,?)`,
		personID, face.EncodeVec(vec), thumbPath, source, model, fp, ts)
	if err != nil {
		return FaceRecord{}, fmt.Errorf("store: add face: %w", err)
	}
	id, _ := res.LastInsertId()
	return FaceRecord{ID: id, PersonID: personID, ThumbPath: thumbPath, Source: source, Model: model, CreatedAt: ts, Vec: vec}, nil
}

// ModelForDim maps an embedding width to the recognizer that produces it.
func ModelForDim(dim int) string {
	switch dim {
	case 128:
		return "sface-128"
	case 512:
		return "arcface-r50"
	}
	return ""
}

// UpdateFaceVec replaces the vector of one enrolled face and re-labels it with
// the model that produced it. Used by the rebuild pass after the recognizer
// changes.
func (s *Store) UpdateFaceVec(ctx context.Context, faceID int64, vec []float32) error {
	model := ModelForDim(len(vec))
	if model == "" {
		return fmt.Errorf("store: face vector must be 128 or 512-d, got %d", len(vec))
	}
	res, err := s.exec(ctx, `UPDATE faces SET vec = ?, model = ?, model_fp = ? WHERE id = ?`,
		face.EncodeVec(vec), model, s.FaceModelFingerprint(model), faceID)
	if err != nil {
		return fmt.Errorf("store: update face: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListFaces returns the enrolled faces of one person, newest first.
func (s *Store) ListFaces(ctx context.Context, personID int64) ([]FaceRecord, error) {
	rows, err := s.query(ctx,
		`SELECT id, person_id, thumb_path, source, model, created_at, vec FROM faces WHERE person_id = ? ORDER BY id DESC`, personID)
	if err != nil {
		return nil, fmt.Errorf("store: list faces: %w", err)
	}
	defer rows.Close()
	var out []FaceRecord
	for rows.Next() {
		var f FaceRecord
		var blob []byte
		if err := rows.Scan(&f.ID, &f.PersonID, &f.ThumbPath, &f.Source, &f.Model, &f.CreatedAt, &blob); err != nil {
			return nil, err
		}
		f.Vec = face.DecodeVec(blob)
		out = append(out, f)
	}
	return out, rows.Err()
}

// GetFace returns one enrolled face (the thumbnail path is what the UI needs).
func (s *Store) GetFace(ctx context.Context, personID, faceID int64) (FaceRecord, error) {
	var f FaceRecord
	var blob []byte
	err := s.db.QueryRowContext(ctx,
		`SELECT id, person_id, thumb_path, source, model, created_at, vec FROM faces WHERE id = ? AND person_id = ?`,
		faceID, personID).Scan(&f.ID, &f.PersonID, &f.ThumbPath, &f.Source, &f.Model, &f.CreatedAt, &blob)
	if errors.Is(err, sql.ErrNoRows) {
		return FaceRecord{}, ErrNotFound
	}
	if err != nil {
		return FaceRecord{}, fmt.Errorf("store: get face: %w", err)
	}
	f.Vec = face.DecodeVec(blob)
	return f, nil
}

// DeleteFace removes one enrolled face.
func (s *Store) DeleteFace(ctx context.Context, personID, faceID int64) error {
	res, err := s.exec(ctx, `DELETE FROM faces WHERE id = ? AND person_id = ?`, faceID, personID)
	if err != nil {
		return fmt.Errorf("store: delete face: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// KnownFaces returns every enrolled vector produced by the given model. Rows
// from another recognizer are skipped: comparing a 128-d SFace vector with a
// 512-d ArcFace vector would either be impossible or, worse, silently wrong.
//
// When the loaded model file has a known identity, vectors from a different file
// are skipped too, even though they carry the same name. They are not deleted —
// the person, the thumbnail and the label stay — they simply stop taking part in
// matching until the operator rebuilds them.
//
// An unknown identity (empty fingerprint) matches only vectors that also have no
// identity: two unverified spaces are at least the same kind of unknown, while a
// fingerprinted vector belongs to a file we can name and therefore must not be
// mixed into a space we cannot.
//
// Legacy vectors (empty fingerprint) keep matching only while the model is in
// the legacy state, that is, before an administrator confirms that the file on
// disk is the one that produced them.
func (s *Store) KnownFaces(ctx context.Context, model string) ([]face.Known, error) {
	fp := s.FaceModelFingerprint(model)
	legacy := s.FaceModelLegacy(model)
	rows, err := s.query(ctx,
		`SELECT f.person_id, p.name, f.vec FROM faces f JOIN persons p ON p.id = f.person_id
		 WHERE (f.model = ? OR (? = '' AND f.model = ''))
		   AND (f.model_fp = ? OR (? AND f.model_fp = ''))`,
		model, model, fp, legacy)
	if err != nil {
		return nil, fmt.Errorf("store: known faces: %w", err)
	}
	defer rows.Close()
	var out []face.Known
	for rows.Next() {
		var k face.Known
		var blob []byte
		if err := rows.Scan(&k.PersonID, &k.Name, &blob); err != nil {
			return nil, err
		}
		k.Vec = face.DecodeVec(blob)
		if len(k.Vec) == 128 || len(k.Vec) == 512 {
			out = append(out, k)
		}
	}
	return out, rows.Err()
}

// CountFacesWithOtherModel is the cheap version of FacesWithOtherModel: the
// settings page polls it, so it must not load 512-float vectors.
//
// A vector is stale when it comes from another model name *or* from another file
// under the same name. The second case is the one that matters after a model
// swap: the rows are quarantined, and a rebuild that only looked at names could
// never repair them.
func (s *Store) CountFacesWithOtherModel(ctx context.Context, model, fp string) (int, error) {
	rows, err := s.query(ctx,
		`SELECT COUNT(*) FROM faces WHERE model <> ? OR (? <> '' AND model_fp <> ?)`,
		model, fp, fp)
	if err != nil {
		return 0, fmt.Errorf("store: count stale faces: %w", err)
	}
	defer rows.Close()
	var n int
	if rows.Next() {
		if err := rows.Scan(&n); err != nil {
			return 0, fmt.Errorf("store: count stale faces: %w", err)
		}
	}
	return n, rows.Err()
}

// FacesWithOtherModel lists enrolled faces that were produced by a different
// recognizer than the one currently configured, including rows quarantined by a
// same-name model swap.
func (s *Store) FacesWithOtherModel(ctx context.Context, model, fp string) ([]FaceRecord, error) {
	rows, err := s.query(ctx,
		`SELECT id, person_id, thumb_path, source, model, created_at, vec FROM faces
		  WHERE model <> ? OR (? <> '' AND model_fp <> ?) ORDER BY id`, model, fp, fp)
	if err != nil {
		return nil, fmt.Errorf("store: stale faces: %w", err)
	}
	defer rows.Close()
	var out []FaceRecord
	for rows.Next() {
		var f FaceRecord
		var blob []byte
		if err := rows.Scan(&f.ID, &f.PersonID, &f.ThumbPath, &f.Source, &f.Model, &f.CreatedAt, &blob); err != nil {
			return nil, err
		}
		f.Vec = face.DecodeVec(blob)
		out = append(out, f)
	}
	return out, rows.Err()
}

// ReplaceEventFaces rewrites the face rows of one event.
func (s *Store) ReplaceEventFaces(ctx context.Context, eventID int64, faces []EventFace) error {
	return s.writeTx(ctx, "replace event faces", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM event_faces WHERE event_id = ?`, eventID); err != nil {
			return err
		}
		ts := nowMS()
		for _, f := range faces {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO event_faces(event_id, person_id, name, score, created_at) VALUES(?,?,?,?,?)`,
				eventID, f.PersonID, f.Name, f.Score, ts); err != nil {
				return fmt.Errorf("store: insert event face: %w", err)
			}
		}
		return nil
	})
}

// SetEventFacePerson labels one event with a person, so the events page shows
// the name as soon as the operator names a candidate. Naming happens after the
// event was written, and the recognition that runs on the next frame may never
// see the same visit again - without this the card stays nameless until a full
// rescan.
func (s *Store) SetEventFacePerson(ctx context.Context, eventID, personID int64, name string, score float64) error {
	if eventID <= 0 || personID <= 0 {
		return ErrNotFound
	}
	return s.writeTx(ctx, "set event face person", func(tx *sql.Tx) error {
		var have int
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM event_faces WHERE event_id = ? AND person_id = ?`,
			eventID, personID).Scan(&have); err != nil {
			return err
		}
		if have > 0 {
			_, err := tx.ExecContext(ctx,
				`UPDATE event_faces SET name = ?, score = MAX(score, ?) WHERE event_id = ? AND person_id = ?`,
				name, score, eventID, personID)
			return err
		}
		// An unnamed row of the same event is the face that was just named.
		res, err := tx.ExecContext(ctx,
			`UPDATE event_faces SET person_id = ?, name = ?, score = ? WHERE event_id = ? AND person_id = 0`,
			personID, name, score, eventID)
		if err != nil {
			return fmt.Errorf("store: label event face: %w", err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			return nil
		}
		_, err = tx.ExecContext(ctx,
			`INSERT INTO event_faces(event_id, person_id, name, score, created_at) VALUES(?,?,?,?,?)`,
			eventID, personID, name, score, nowMS())
		return err
	})
}

// EventFacesFor batches the face rows of several events.
func (s *Store) EventFacesFor(ctx context.Context, ids []int64) (map[int64][]EventFace, error) {
	out := make(map[int64][]EventFace, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	marks := make([]string, len(ids))
	for i, id := range ids {
		args[i] = id
		marks[i] = "?"
	}
	rows, err := s.query(ctx,
		`SELECT event_id, person_id, name, score FROM event_faces WHERE event_id IN (`+strings.Join(marks, ",")+`) ORDER BY score DESC`,
		args...)
	if err != nil {
		return nil, fmt.Errorf("store: event faces: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var f EventFace
		if err := rows.Scan(&f.EventID, &f.PersonID, &f.Name, &f.Score); err != nil {
			return nil, err
		}
		out[f.EventID] = append(out[f.EventID], f)
	}
	return out, rows.Err()
}
