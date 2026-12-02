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

// AddFace stores one embedding for a person.
func (s *Store) AddFace(ctx context.Context, personID int64, vec []float32, thumbPath, source string) (FaceRecord, error) {
	if len(vec) != 128 {
		return FaceRecord{}, fmt.Errorf("store: face vector must be 128-d, got %d", len(vec))
	}
	ts := nowMS()
	res, err := s.exec(ctx,
		`INSERT INTO faces(person_id, vec, thumb_path, source, created_at) VALUES(?,?,?,?,?)`,
		personID, face.EncodeVec(vec), thumbPath, source, ts)
	if err != nil {
		return FaceRecord{}, fmt.Errorf("store: add face: %w", err)
	}
	id, _ := res.LastInsertId()
	return FaceRecord{ID: id, PersonID: personID, ThumbPath: thumbPath, Source: source, CreatedAt: ts, Vec: vec}, nil
}

// ListFaces returns the enrolled faces of one person, newest first.
func (s *Store) ListFaces(ctx context.Context, personID int64) ([]FaceRecord, error) {
	rows, err := s.query(ctx,
		`SELECT id, person_id, thumb_path, source, created_at, vec FROM faces WHERE person_id = ? ORDER BY id DESC`, personID)
	if err != nil {
		return nil, fmt.Errorf("store: list faces: %w", err)
	}
	defer rows.Close()
	var out []FaceRecord
	for rows.Next() {
		var f FaceRecord
		var blob []byte
		if err := rows.Scan(&f.ID, &f.PersonID, &f.ThumbPath, &f.Source, &f.CreatedAt, &blob); err != nil {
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
		`SELECT id, person_id, thumb_path, source, created_at, vec FROM faces WHERE id = ? AND person_id = ?`,
		faceID, personID).Scan(&f.ID, &f.PersonID, &f.ThumbPath, &f.Source, &f.CreatedAt, &blob)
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

// KnownFaces returns every enrolled vector for matching.
func (s *Store) KnownFaces(ctx context.Context) ([]face.Known, error) {
	rows, err := s.query(ctx,
		`SELECT f.person_id, p.name, f.vec FROM faces f JOIN persons p ON p.id = f.person_id`)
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
		if len(k.Vec) == 128 {
			out = append(out, k)
		}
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
