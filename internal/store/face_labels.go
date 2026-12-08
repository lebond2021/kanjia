package store

import (
	"context"
	"time"
)

// FaceLabel is the operator's answer to "is this candidate that person?".
// PersonID 0 means "nobody in the library" — the useful negative sample: it is
// what turns a score distribution into a precision estimate.
type FaceLabel struct {
	CandidateID int64 `json:"candidate_id"`
	PersonID    int64 `json:"person_id"`
	TSMS        int64 `json:"ts_ms"`
}

// SetFaceLabel records or replaces the label for one candidate.
func (s *Store) SetFaceLabel(ctx context.Context, candidateID, personID int64) error {
	if candidateID <= 0 {
		return nil
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO face_labels(candidate_id, person_id, ts_ms) VALUES(?,?,?)
		 ON CONFLICT(candidate_id) DO UPDATE SET person_id=excluded.person_id, ts_ms=excluded.ts_ms`,
		candidateID, personID, time.Now().UnixMilli())
	return err
}

// ListFaceLabels returns every label, newest first.
func (s *Store) ListFaceLabels(ctx context.Context) ([]FaceLabel, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT candidate_id, person_id, ts_ms FROM face_labels ORDER BY ts_ms DESC LIMIT 5000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FaceLabel, 0, 64)
	for rows.Next() {
		var l FaceLabel
		if err := rows.Scan(&l.CandidateID, &l.PersonID, &l.TSMS); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
