package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
)

// VecHash is the business identity of a face vector: the same frame decoded
// twice produces the same float32 bytes, so the same sighting produces the same
// hash even when the crop file gets a new generation suffix. The unique index
// on (event_id, vec_hash) therefore survives a retry, while (event_id,
// thumb_path) could not — every attempt writes a new file name.
//
// It is truncated to 128 bits: this is a de-duplication key, not a signature,
// and a collision would only merge two crops of one event.
func VecHash(vec []byte) string {
	if len(vec) == 0 {
		return ""
	}
	sum := sha256.Sum256(vec)
	return hex.EncodeToString(sum[:16])
}

// FaceScanCommit is the single write a backfill pass performs on business data.
//
// Everything a pass changes — new candidates, merged sightings, the crops it
// replaced, the event's face_status — goes through one transaction that first
// re-reads the queue row and refuses to write unless the caller still holds the
// claim. Round 02 only guarded the final queue update, so an executor whose
// lease had expired could still insert candidates, delete other people's crops
// and rewrite the event verdict, and the loss was only noticed at the end.
type FaceScanCommit struct {
	EventID    int64
	ClaimToken string
	// Insert holds new candidates; ThumbPath must already point at a file.
	Insert []FaceCandidate
	// Merge holds existing rows to bump (ID set), carrying the new values.
	Merge []FaceCandidate
	// KeepBelow is the quality below which older crops of the event are
	// dropped, unless they are named, labelled, or listed in KeepPaths.
	KeepBelow float64
	KeepPaths []string
	// Status is written to events.face_status when non-empty.
	Status string
	AtMS   int64
}

// FaceScanCommitResult reports what the transaction actually did. Orphans are
// crop files the caller wrote for rows that the unique index refused: the pass
// must delete them, because no row will ever reference them.
type FaceScanCommitResult struct {
	Inserted int
	Merged   int
	Dropped  int
	Orphans  []string
}

// CommitFaceScan applies one backfill pass atomically and only while the claim
// token is still current. ErrFaceScanClaimLost means nothing was written.
func (s *Store) CommitFaceScan(ctx context.Context, c FaceScanCommit) (FaceScanCommitResult, error) {
	var res FaceScanCommitResult
	if c.EventID <= 0 {
		return res, errors.New("store: face scan commit needs an event")
	}
	if c.AtMS == 0 {
		c.AtMS = nowMS()
	}
	err := s.writeTx(ctx, "commit face scan", func(tx *sql.Tx) error {
		var state, token string
		err := tx.QueryRowContext(ctx,
			`SELECT state, claim_token FROM face_scan_tasks WHERE event_id = ?`, c.EventID).
			Scan(&state, &token)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrFaceScanClaimLost
		}
		if err != nil {
			return err
		}
		if state != FaceScanRunning || token == "" || token != c.ClaimToken {
			return ErrFaceScanClaimLost
		}
		for _, m := range c.Merge {
			if m.ID == 0 {
				continue
			}
			r, err := tx.ExecContext(ctx, `
				UPDATE face_candidates
				SET seen = ?, score = ?, quality = ?, state = ?, person_id = ?, name = ?,
				    thumb_path = CASE WHEN ? <> '' THEN ? ELSE thumb_path END, last_seen_at = ?
				WHERE id = ?`,
				m.Seen, m.Score, m.Quality, m.State, m.PersonID, m.Name,
				m.ThumbPath, m.ThumbPath, m.LastSeenMS, m.ID)
			if err != nil {
				return fmt.Errorf("store: bump face candidate: %w", err)
			}
			if n, _ := r.RowsAffected(); n > 0 {
				res.Merged++
			}
		}
		for _, cand := range c.Insert {
			if cand.VecHash == "" {
				cand.VecHash = VecHash(cand.Vec)
			}
			r, err := tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO face_candidates(event_id, lens_id, thumb_path, vec, vec_hash, score, quality, state, person_id, name, created_at, seen, last_seen_at)
				VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				cand.EventID, cand.LensID, cand.ThumbPath, cand.Vec, cand.VecHash,
				cand.Score, cand.Quality, cand.State, cand.PersonID, cand.Name,
				cand.CreatedAt, maxInt(cand.Seen, 1), cand.LastSeenMS)
			if err != nil {
				return fmt.Errorf("store: insert face candidate: %w", err)
			}
			if n, _ := r.RowsAffected(); n == 0 {
				// The same vector is already stored for this event: a retry of
				// a pass that committed but never reported back.
				res.Orphans = append(res.Orphans, cand.ThumbPath)
				continue
			}
			res.Inserted++
		}
		q := `DELETE FROM face_candidates
		       WHERE event_id = ? AND person_id = 0 AND quality < ?
		         AND id NOT IN (SELECT candidate_id FROM face_labels)`
		args := []any{c.EventID, c.KeepBelow}
		if len(c.KeepPaths) > 0 {
			q += ` AND thumb_path NOT IN (` + placeholders(len(c.KeepPaths)) + `)`
			for _, p := range c.KeepPaths {
				args = append(args, p)
			}
		}
		r, err := tx.ExecContext(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("store: delete replaced candidates: %w", err)
		}
		if n, _ := r.RowsAffected(); n > 0 {
			res.Dropped = int(n)
		}
		if c.Status != "" {
			if _, err := tx.ExecContext(ctx,
				`UPDATE events SET face_status = ? WHERE id = ?`, c.Status, c.EventID); err != nil {
				return fmt.Errorf("store: set face status: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrFaceScanClaimLost) {
			return FaceScanCommitResult{}, ErrFaceScanClaimLost
		}
		return FaceScanCommitResult{}, err
	}
	return res, nil
}

// FaceScanClaimHeld reports whether the token still owns the event. The worker
// uses it before spending a decode on an event another executor has taken over.
func (s *Store) FaceScanClaimHeld(ctx context.Context, eventID int64, token string) (bool, error) {
	var state, held string
	err := s.db.QueryRowContext(ctx,
		`SELECT state, claim_token FROM face_scan_tasks WHERE event_id = ?`, eventID).
		Scan(&state, &held)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: read face scan claim: %w", err)
	}
	return state == FaceScanRunning && held != "" && held == token, nil
}
