package store

import (
	"context"
	"fmt"
	"strings"
)

// DetectionBucket is one histogram cell of the playback detection index.
type DetectionBucket struct {
	BucketMS int64  `json:"ms"`
	Type     string `json:"type"`
	Count    int    `json:"count"`
}

// DetectionBuckets groups events into fixed buckets aligned to the epoch. The
// playback page uses it to draw the "when was something happening" ribbon
// without pulling every event row.
func (s *Store) DetectionBuckets(ctx context.Context, lensID string, fromMS, toMS, bucketMS int64, types []string) ([]DetectionBucket, error) {
	if bucketMS <= 0 {
		bucketMS = 300_000
	}
	where := []string{"start_ms >= ?", "start_ms < ?"}
	args := []any{fromMS, toMS}
	if lensID != "" {
		where = append(where, "lens_id = ?")
		args = append(args, lensID)
	}
	if len(types) > 0 {
		ph := make([]string, len(types))
		for i, t := range types {
			ph[i] = "?"
			args = append(args, t)
		}
		where = append(where, "type IN ("+strings.Join(ph, ",")+")")
	}
	q := fmt.Sprintf(`SELECT (start_ms / ?) * ? AS bucket, type, COUNT(*)
		FROM events WHERE %s GROUP BY bucket, type ORDER BY bucket ASC`, strings.Join(where, " AND "))
	args = append([]any{bucketMS, bucketMS}, args...)
	rows, err := s.query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: detection buckets: %w", err)
	}
	defer rows.Close()
	out := make([]DetectionBucket, 0, 64)
	for rows.Next() {
		var b DetectionBucket
		if err := rows.Scan(&b.BucketMS, &b.Type, &b.Count); err != nil {
			return nil, fmt.Errorf("store: scan detection bucket: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
