package store

import (
	"context"
	"fmt"
)

// SeriesPoint is one bucket of the event histogram.
type SeriesPoint struct {
	BucketMS int64  `json:"bucket_ms"`
	Type     string `json:"type"`
	Count    int    `json:"count"`
}

// EventSeries aggregates events into fixed buckets, split by type. bucketMS is
// the bucket width in milliseconds (for example hourly = 3_600_000).
func (s *Store) EventSeries(ctx context.Context, fromMS, toMS, bucketMS int64, lensID string) ([]SeriesPoint, error) {
	if bucketMS <= 0 {
		bucketMS = 3600_000
	}
	q := `SELECT (start_ms / ?) * ? AS bucket, type, COUNT(*)
	        FROM events
	       WHERE start_ms >= ? AND start_ms < ?`
	args := []any{bucketMS, bucketMS, fromMS, toMS}
	if lensID != "" {
		q += ` AND lens_id = ?`
		args = append(args, lensID)
	}
	q += ` GROUP BY bucket, type ORDER BY bucket`

	rows, err := s.query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: event series: %w", err)
	}
	defer rows.Close()

	var out []SeriesPoint
	for rows.Next() {
		var p SeriesPoint
		if err := rows.Scan(&p.BucketMS, &p.Type, &p.Count); err != nil {
			return nil, fmt.Errorf("store: scan series: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpdateLensSettings replaces the free-form settings blob of one lens.
func (s *Store) UpdateLensSettings(ctx context.Context, id, settings string) error {
	res, err := s.exec(ctx, `UPDATE lenses SET settings_json = ? WHERE id = ?`, settings, id)
	if err != nil {
		return fmt.Errorf("store: update lens settings: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateLensQuality changes the stream quality tier of one lens.
func (s *Store) UpdateLensQuality(ctx context.Context, id string, quality int) error {
	res, err := s.exec(ctx, `UPDATE lenses SET quality = ? WHERE id = ?`, quality, id)
	if err != nil {
		return fmt.Errorf("store: update lens quality: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
