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
	// VecHash is the business identity of the vector (see VecHash). It is what
	// stops a retry from storing the same sighting twice when the crop file
	// name changed.
	VecHash   string  `json:"-"`
	Score     float64 `json:"score"`
	Quality   float64 `json:"quality"`
	State     string  `json:"state"`
	PersonID  int64   `json:"person_id"`
	Name      string  `json:"name"`
	CreatedAt int64   `json:"created_at"`
	// Seen counts how many times this face was spotted inside the merge
	// window, so the picker can say "same person, three times" instead of
	// listing three near-identical crops.
	Seen       int   `json:"seen"`
	LastSeenMS int64 `json:"last_seen_at"`
}

// InsertFaceCandidate stores one detection. Vector is 128-d float32 bytes.
//
// A crop that is already stored for this event is ignored rather than treated
// as an error, and the returned id is 0 in that case. Callers that count what
// they stored must look at the id: LastInsertId after an ignored INSERT still
// returns the previous row's id, which is how "stored" used to be overcounted.
func (s *Store) InsertFaceCandidate(ctx context.Context, c FaceCandidate) (int64, error) {
	if len(c.Vec) == 0 {
		return 0, errors.New("store: face candidate vector is required")
	}
	if c.CreatedAt == 0 {
		c.CreatedAt = nowMS()
	}
	if c.VecHash == "" {
		c.VecHash = VecHash(c.Vec)
	}
	res, err := s.exec(ctx, `
		INSERT OR IGNORE INTO face_candidates(event_id, lens_id, thumb_path, vec, vec_hash, score, quality, state, person_id, name, created_at, seen, last_seen_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		c.EventID, c.LensID, c.ThumbPath, c.Vec, c.VecHash, c.Score, c.Quality, c.State, c.PersonID, c.Name, c.CreatedAt,
		maxInt(c.Seen, 1), c.LastSeenMS)
	if err != nil {
		return 0, fmt.Errorf("store: insert face candidate: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, nil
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
// ListUnknownCandidateVectors returns the unnamed candidates with their vectors.
// The picker lists crops without them (the image is what matters there), but
// ranking a candidate against a person needs the numbers, and loading 400 of
// them one GetFaceCandidate at a time is 400 queries.
func (s *Store) ListUnknownCandidateVectors(ctx context.Context, limit int) ([]FaceCandidate, error) {
	if limit <= 0 || limit > 1000 {
		limit = 400
	}
	rows, err := s.query(ctx, `SELECT id, event_id, lens_id, thumb_path, score, quality, state,
	                                  person_id, name, created_at, seen, last_seen_at, vec
	                             FROM face_candidates WHERE person_id = 0
	                            ORDER BY quality DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list candidate vectors: %w", err)
	}
	defer rows.Close()
	out := make([]FaceCandidate, 0, limit)
	for rows.Next() {
		var c FaceCandidate
		if err := rows.Scan(&c.ID, &c.EventID, &c.LensID, &c.ThumbPath, &c.Score, &c.Quality,
			&c.State, &c.PersonID, &c.Name, &c.CreatedAt, &c.Seen, &c.LastSeenMS, &c.Vec); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ListFaceCandidatesSorted(ctx context.Context, limit int, onlyUnknown bool, order string) ([]FaceCandidate, error) {
	if limit <= 0 || limit > 200 {
		limit = 24
	}
	q := `SELECT id, event_id, lens_id, thumb_path, score, quality, state, person_id, name, created_at, seen, last_seen_at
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
		if err := rows.Scan(&c.ID, &c.EventID, &c.LensID, &c.ThumbPath, &c.Score, &c.Quality, &c.State, &c.PersonID, &c.Name, &c.CreatedAt, &c.Seen, &c.LastSeenMS); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// FaceCandidateEventIDs lists the events that already have a crop worth keeping.
//
// The backfill uses this to skip work, so the bar matters: an event whose only
// crops were made by an older pass (thumbnail pixels, wrong gate) sits below it
// and gets scanned again. Reading the candidate list instead of this set was a
// bug once — ListFaceCandidates clamps its limit to 200, so the "already seen"
// set silently shrank to the newest handful of events.
func (s *Store) FaceCandidateEventIDs(ctx context.Context, minQuality float64) (map[int64]bool, error) {
	rows, err := s.query(ctx, `SELECT DISTINCT event_id FROM face_candidates WHERE quality >= ?`, minQuality)
	if err != nil {
		return nil, fmt.Errorf("store: list candidate events: %w", err)
	}
	defer rows.Close()
	out := make(map[int64]bool, 64)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// DeleteFaceCandidatesForEvent drops the crops of one event that fall below the
// bar, so a rescan can put better ones in their place. Rows already attached to
// a person are kept: an operator decided those, not the scanner. So are rows a
// face_labels verdict points at — deleting one of those leaves the label
// describing a face that no longer exists.
func (s *Store) DeleteFaceCandidatesForEvent(ctx context.Context, eventID int64, belowQuality float64) (int64, error) {
	if eventID <= 0 {
		return 0, nil
	}
	res, err := s.exec(ctx,
		`DELETE FROM face_candidates
		  WHERE event_id = ? AND person_id = 0 AND quality < ?
		    AND id NOT IN (SELECT candidate_id FROM face_labels)`,
		eventID, belowQuality)
	if err != nil {
		return 0, fmt.Errorf("store: delete weak candidates: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// DeleteFaceCandidatesForEventExcept is the rescan's cleanup: it drops the weak
// crops of one event but keeps the ones the rescan just wrote (and, again, any
// row an operator attached to a person).
//
// The old code deleted first and wrote second, so a failed insert left the event
// with no crop at all — worse than the one it replaced. Writing first and
// pruning afterwards makes the pass idempotent and leaves the old crops in place
// when the new ones cannot be stored.
func (s *Store) DeleteFaceCandidatesForEventExcept(ctx context.Context, eventID int64, belowQuality float64, keepPaths []string) (int64, error) {
	if eventID <= 0 {
		return 0, nil
	}
	q := `DELETE FROM face_candidates
	       WHERE event_id = ? AND person_id = 0 AND quality < ?
	         AND id NOT IN (SELECT candidate_id FROM face_labels)`
	args := []any{eventID, belowQuality}
	if len(keepPaths) > 0 {
		q += ` AND thumb_path NOT IN (` + placeholders(len(keepPaths)) + `)`
		for _, p := range keepPaths {
			args = append(args, p)
		}
	}
	res, err := s.exec(ctx, q, args...)
	if err != nil {
		return 0, fmt.Errorf("store: delete replaced candidates: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// GetFaceCandidate loads one row including the embedding.
func (s *Store) GetFaceCandidate(ctx context.Context, id int64) (FaceCandidate, error) {
	var c FaceCandidate
	err := s.db.QueryRowContext(ctx, `
		SELECT id, event_id, lens_id, thumb_path, vec, score, quality, state, person_id, name, created_at, seen, last_seen_at
		FROM face_candidates WHERE id = ?`, id).
		Scan(&c.ID, &c.EventID, &c.LensID, &c.ThumbPath, &c.Vec, &c.Score, &c.Quality, &c.State, &c.PersonID, &c.Name, &c.CreatedAt, &c.Seen, &c.LastSeenMS)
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

// DeleteFaceCandidate drops one candidate row and its label. The crop file
// stays on disk; the thumbnail janitor owns files.
func (s *Store) DeleteFaceCandidate(ctx context.Context, id int64) error {
	res, err := s.exec(ctx, `DELETE FROM face_candidates WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete face candidate: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := s.exec(ctx, `DELETE FROM face_labels WHERE candidate_id = ?`, id); err != nil {
		return fmt.Errorf("store: delete face label: %w", err)
	}
	return nil
}

// RecentFaceCandidates returns the candidates of one lens whose sighting time
// falls inside [fromMS, toMS], vectors included: the caller compares them to
// decide whether the face it just saw is a new sighting or the same person
// again. Both bounds matter — a backfill looks at old events, and a lower bound
// alone would match today's rows.
func (s *Store) RecentFaceCandidates(ctx context.Context, lensID string, fromMS, toMS int64, limit int) ([]FaceCandidate, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.query(ctx, `
		SELECT id, event_id, lens_id, thumb_path, vec, score, quality, state, person_id, name, created_at, seen, last_seen_at
		FROM face_candidates WHERE lens_id = ? AND created_at >= ? AND created_at <= ?
		ORDER BY id DESC LIMIT ?`, lensID, fromMS, toMS, limit)
	if err != nil {
		return nil, fmt.Errorf("store: recent face candidates: %w", err)
	}
	defer rows.Close()
	out := make([]FaceCandidate, 0, limit)
	for rows.Next() {
		var c FaceCandidate
		if err := rows.Scan(&c.ID, &c.EventID, &c.LensID, &c.ThumbPath, &c.Vec, &c.Score,
			&c.Quality, &c.State, &c.PersonID, &c.Name, &c.CreatedAt, &c.Seen, &c.LastSeenMS); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// BumpFaceCandidate records another sighting on an existing row: the count
// grows, the score and quality keep the best of the two, and the thumbnail is
// replaced only when the new frame is clearer than the stored one.
func (s *Store) BumpFaceCandidate(ctx context.Context, id int64, seen int, score, quality float64,
	state string, personID int64, name, thumb string, lastSeenMS int64) error {
	res, err := s.exec(ctx, `
		UPDATE face_candidates
		SET seen = ?, score = ?, quality = ?, state = ?, person_id = ?, name = ?,
		    thumb_path = CASE WHEN ? <> '' THEN ? ELSE thumb_path END, last_seen_at = ?
		WHERE id = ?`,
		seen, score, quality, state, personID, name, thumb, thumb, lastSeenMS, id)
	if err != nil {
		return fmt.Errorf("store: bump face candidate: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PruneFaceCandidates keeps the newest keep rows and deletes the rest.
//
// Two kinds of row are never pruned: one an operator attached to a person, and
// one carrying a face_labels verdict. Pruning those loses a human decision — the
// label survived while the face it described was deleted, so the picker pointed
// at a row that no longer existed. Labels orphaned by older prunes are cleaned
// up in the same transaction.
func (s *Store) PruneFaceCandidates(ctx context.Context, keep int) (int64, error) {
	if keep <= 0 {
		return 0, nil
	}
	var n int64
	err := s.writeTx(ctx, "prune face candidates", func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
			DELETE FROM face_candidates
			 WHERE id NOT IN (SELECT id FROM face_candidates ORDER BY id DESC LIMIT ?)
			   AND person_id = 0
			   AND id NOT IN (SELECT candidate_id FROM face_labels)`, keep)
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
		_, err = tx.ExecContext(ctx,
			`DELETE FROM face_labels WHERE candidate_id NOT IN (SELECT id FROM face_candidates)`)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("store: prune face candidates: %w", err)
	}
	return n, nil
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
