package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// FaceModelState records which file produced the vectors of one model name.
//
// The name alone is not an identity: "sface-128" says 128 dimensions and nothing
// about which weights produced them. Two different files under the same name
// give vectors in different spaces, and comparing them would be silently wrong.
// This row is what makes the difference visible — and, with faces.model_fp,
// makes it enforceable at query time.
type FaceModelState struct {
	Name      string `json:"name"`
	FP        string `json:"fp"`
	Dim       int    `json:"dim"`
	State     string `json:"state"` // ok | changed | unknown
	UpdatedMS int64  `json:"updated_ms"`
	Note      string `json:"note,omitempty"`
}

// Model state values.
const (
	FaceModelOK      = "ok"
	FaceModelChanged = "changed"
	FaceModelUnknown = "unknown"

	// FaceModelLegacy means the model file is known but the vectors that already
	// exist predate any fingerprint. Nothing recorded which file produced them,
	// so they are neither verified nor discarded: they keep matching (otherwise
	// an upgrade would silently stop recognising everybody) and the status says
	// the identity still needs a human decision.
	FaceModelLegacy = "legacy"
)

// SetFaceModelLegacy switches legacy matching for one model name.
//
// While it is on, vectors with an empty fingerprint keep matching. It is turned
// on only when the store already holds vectors from before fingerprints
// existed, and turned off when an administrator confirms the identity.
func (s *Store) SetFaceModelLegacy(name string, on bool) {
	s.faceFPMu.Lock()
	defer s.faceFPMu.Unlock()
	if s.faceLegacy == nil {
		s.faceLegacy = make(map[string]bool)
	}
	if on {
		s.faceLegacy[name] = true
		return
	}
	delete(s.faceLegacy, name)
}

// FaceModelLegacy reports whether unverified vectors still take part in
// matching for this model name.
func (s *Store) FaceModelLegacy(name string) bool {
	s.faceFPMu.RLock()
	defer s.faceFPMu.RUnlock()
	return s.faceLegacy[name]
}

// CountLegacyFaces counts the vectors of a model name that carry no identity.
func (s *Store) CountLegacyFaces(ctx context.Context, name string) (int, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM faces WHERE model = ? AND model_fp = ''`, name)
	var n int
	if err := row.Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count legacy faces: %w", err)
	}
	return n, nil
}

// SetFaceModelFingerprint sets the in-memory identity used for new writes and
// for matching. Passing an empty fingerprint restores the pre-fingerprint
// behaviour (match by name only) instead of quarantining everything.
func (s *Store) SetFaceModelFingerprint(name, fp string) {
	s.faceFPMu.Lock()
	defer s.faceFPMu.Unlock()
	if s.faceFP == nil {
		s.faceFP = make(map[string]string)
	}
	if fp == "" {
		delete(s.faceFP, name)
		return
	}
	s.faceFP[name] = fp
}

// FaceModelFingerprint returns the identity currently used for matching.
func (s *Store) FaceModelFingerprint(name string) string {
	s.faceFPMu.RLock()
	defer s.faceFPMu.RUnlock()
	return s.faceFP[name]
}

// GetFaceModelState reads the stored identity of one model name.
func (s *Store) GetFaceModelState(ctx context.Context, name string) (FaceModelState, bool, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT name, fp, dim, state, updated_ms, note FROM face_model_state WHERE name = ?`, name)
	var st FaceModelState
	err := row.Scan(&st.Name, &st.FP, &st.Dim, &st.State, &st.UpdatedMS, &st.Note)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return FaceModelState{}, false, nil
		}
		return FaceModelState{}, false, fmt.Errorf("store: face model state: %w", err)
	}
	return st, true, nil
}

// SaveFaceModelState writes the identity and its verdict.
func (s *Store) SaveFaceModelState(ctx context.Context, st FaceModelState) error {
	_, err := s.exec(ctx,
		`INSERT INTO face_model_state(name, fp, dim, state, updated_ms, note) VALUES(?,?,?,?,?,?)
		 ON CONFLICT(name) DO UPDATE SET fp = excluded.fp, dim = excluded.dim,
		   state = excluded.state, updated_ms = excluded.updated_ms, note = excluded.note`,
		st.Name, st.FP, st.Dim, st.State, st.UpdatedMS, st.Note)
	if err != nil {
		return fmt.Errorf("store: save face model state: %w", err)
	}
	return nil
}

// AdoptLegacyFaces stamps the current identity onto vectors that predate it.
// It is only called when no state row exists for the name — that is, on the
// first run after the upgrade — so it cannot overwrite a known identity with a
// newer one. The adoption is disclosed in the status endpoint: those vectors are
// *assumed* to come from this file, because nothing recorded which one made them.
func (s *Store) AdoptLegacyFaces(ctx context.Context, name, fp string) (int64, error) {
	if fp == "" {
		return 0, nil
	}
	res, err := s.exec(ctx,
		`UPDATE faces SET model_fp = ? WHERE model = ? AND model_fp = ''`, fp, name)
	if err != nil {
		return 0, fmt.Errorf("store: adopt legacy faces: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// FaceModelSplit counts the vectors of one model name that are usable with the
// given identity and those that are quarantined because another file made them.
func (s *Store) FaceModelSplit(ctx context.Context, name, fp string) (total, usable, quarantined int, err error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*),
		        COALESCE(SUM(CASE WHEN model_fp = ? OR ? = '' THEN 1 ELSE 0 END), 0)
		   FROM faces WHERE model = ?`, fp, fp, name)
	if err := row.Scan(&total, &usable); err != nil {
		return 0, 0, 0, fmt.Errorf("store: face model split: %w", err)
	}
	return total, usable, total - usable, nil
}
