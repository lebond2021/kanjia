package store

import (
	"context"
	"fmt"
)

// FaceFileRef is one database reference to a file under the faces directory.
// The reconciliation has to know every table that can point at a file, not just
// face_candidates: an enrolled face keeps its own thumbnail, and a candidate that
// was promoted to a person may be the only remaining reference to that picture.
type FaceFileRef struct {
	Kind string `json:"kind"` // face | candidate
	ID   int64  `json:"id"`
	Path string `json:"path"`
}

// FaceFileRefs returns every stored path that is supposed to exist on disk.
// Rows with an empty path are skipped: they were stored without a picture and
// must not be reported as missing files.
func (s *Store) FaceFileRefs(ctx context.Context) ([]FaceFileRef, error) {
	var out []FaceFileRef
	queries := []struct {
		kind string
		sql  string
	}{
		{"face", `SELECT id, thumb_path FROM faces WHERE thumb_path <> ''`},
		{"candidate", `SELECT id, thumb_path FROM face_candidates WHERE thumb_path <> ''`},
	}
	for _, q := range queries {
		rows, err := s.query(ctx, q.sql)
		if err != nil {
			return nil, fmt.Errorf("store: face file refs (%s): %w", q.kind, err)
		}
		for rows.Next() {
			var ref FaceFileRef
			ref.Kind = q.kind
			if err := rows.Scan(&ref.ID, &ref.Path); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, ref)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}
