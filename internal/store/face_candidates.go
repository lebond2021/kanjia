package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"kanjia/internal/face"
)

// FaceCandidate is one face the detector saw in an event frame. It is kept
// after recognition so the UI can offer "pick a face you have already seen"
// instead of asking the operator to dig up a photo.
type FaceCandidate struct {
	ID        int64   `json:"id"`
	EventID   int64   `json:"event_id"`
	LensID    string  `json:"lens_id"`
	ThumbPath string  `json:"-"`
	Vec       []byte  `json:"-"`
	Score     float64 `json:"score"`
	Quality   float64 `json:"quality"`
	State     string  `json:"state"`
	PersonID  int64   `json:"person_id"`
	Name      string  `json:"name"`
	CreatedAt int64   `json:"created_at"`
}

// InsertFaceCandidate stores one detection. Vector is 128-d float32 bytes.
func (s *Store) InsertFaceCandidate(ctx context.Context, c FaceCandidate) (int64, error) {
	if len(c.Vec) == 0 {
		return 0, errors.New("store: face candidate vector is required")
	}
	if c.CreatedAt == 0 {
		c.CreatedAt = nowMS()
	}
	res, err := s.exec(ctx, `
		INSERT OR IGNORE INTO face_candidates(event_id, lens_id, thumb_path, vec, score, quality, state, person_id, name, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?)`,
		c.EventID, c.LensID, c.ThumbPath, c.Vec, c.Score, c.Quality, c.State, c.PersonID, c.Name, c.CreatedAt)
	if err != nil {
		return 0, fmt.Errorf("store: insert face candidate: %w", err)
	}
	return res.LastInsertId()
}

// candidateOrder turns the API's sort name into SQL. The value is spliced into
// the query, so it is a whitelist and not a pass-through.
func candidateOrder(order string) string {
	switch order {
	case "quality":
		return "quality DESC, score DESC, id DESC"
	case "score":
		return "score DESC, id DESC"
	default:
		return "id DESC"
	}
}

// ListFaceCandidates returns newest first. onlyUnknown hides faces already
// matched to a person, which is what the enrolment picker wants by default.
func (s *Store) ListFaceCandidates(ctx context.Context, limit int, onlyUnknown bool) ([]FaceCandidate, error) {
	return s.ListFaceCandidatesSorted(ctx, limit, onlyUnknown, "")
}

// ListFaceCandidatesSorted is the same list with an order the caller picks.
// Sorting by quality puts the frames a person can actually be recognised from
// at the top, which is what the enrolment picker should show first.
func (s *Store) ListFaceCandidatesSorted(ctx context.Context, limit int, onlyUnknown bool, order string) ([]FaceCandidate, error) {
	if limit <= 0 || limit > 200 {
		limit = 24
	}
	q := `SELECT id, event_id, lens_id, thumb_path, score, quality, state, person_id, name, created_at
	      FROM face_candidates`
	if onlyUnknown {
		q += ` WHERE person_id = 0`
	}
	q += ` ORDER BY ` + candidateOrder(order) + ` LIMIT ?`
	rows, err := s.query(ctx, q, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list face candidates: %w", err)
	}
	defer rows.Close()
	out := make([]FaceCandidate, 0, limit)
	for rows.Next() {
		var c FaceCandidate
		if err := rows.Scan(&c.ID, &c.EventID, &c.LensID, &c.ThumbPath, &c.Score, &c.Quality, &c.State, &c.PersonID, &c.Name, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetFaceCandidate loads one row including the embedding.
func (s *Store) GetFaceCandidate(ctx context.Context, id int64) (FaceCandidate, error) {
	var c FaceCandidate
	err := s.db.QueryRowContext(ctx, `
		SELECT id, event_id, lens_id, thumb_path, vec, score, quality, state, person_id, name, created_at
		FROM face_candidates WHERE id = ?`, id).
		Scan(&c.ID, &c.EventID, &c.LensID, &c.ThumbPath, &c.Vec, &c.Score, &c.Quality, &c.State, &c.PersonID, &c.Name, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return FaceCandidate{}, ErrNotFound
	}
	if err != nil {
		return FaceCandidate{}, fmt.Errorf("store: get face candidate: %w", err)
	}
	return c, nil
}

// MarkFaceCandidatePerson records who a candidate was enrolled as.
func (s *Store) MarkFaceCandidatePerson(ctx context.Context, id, personID int64, name string) error {
	_, err := s.exec(ctx,
		`UPDATE face_candidates SET person_id = ?, name = ? WHERE id = ?`, personID, name, id)
	return err
}

// DeleteFaceCandidate drops one candidate row (the crop file stays on disk).
func (s *Store) DeleteFaceCandidate(ctx context.Context, id int64) error {
	res, err := s.exec(ctx, `DELETE FROM face_candidates WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete face candidate: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PruneFaceCandidates keeps the newest keep rows and deletes the rest.
func (s *Store) PruneFaceCandidates(ctx context.Context, keep int) (int64, error) {
	if keep <= 0 {
		return 0, nil
	}
	res, err := s.exec(ctx, `
		DELETE FROM face_candidates
		WHERE id NOT IN (SELECT id FROM face_candidates ORDER BY id DESC LIMIT ?)`, keep)
	if err != nil {
		return 0, fmt.Errorf("store: prune face candidates: %w", err)
	}
	return res.RowsAffected()
}

// CountFaceCandidates reports how many candidates are stored.
func (s *Store) CountFaceCandidates(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM face_candidates`).Scan(&n)
	return n, err
}

// CandidateVector decodes a candidate embedding into float32.
func (c FaceCandidate) CandidateVector() ([]float32, error) {
	if len(c.Vec)%4 != 0 || len(c.Vec) == 0 {
		return nil, errors.New("store: bad candidate vector length")
	}
	return face.DecodeVec(c.Vec), nil
}
