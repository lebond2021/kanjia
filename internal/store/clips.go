package store

import (
	"context"
	"fmt"
)

// EventsWithClips maps event id -> clip path for every event that has one.
// The reconciler uses it to find clip files nothing points at and clip paths
// whose file has been deleted.
func (s *Store) EventsWithClips(ctx context.Context) (map[int64]string, error) {
	rows, err := s.query(ctx, `SELECT id, clip_path FROM events WHERE clip_path <> ''`)
	if err != nil {
		return nil, fmt.Errorf("store: events with clips: %w", err)
	}
	defer rows.Close()
	out := make(map[int64]string)
	for rows.Next() {
		var id int64
		var path string
		if err := rows.Scan(&id, &path); err != nil {
			return nil, fmt.Errorf("store: scan clip: %w", err)
		}
		out[id] = path
	}
	return out, rows.Err()
}

// ClearEventClip forgets a clip path whose file no longer exists, so the UI
// stops offering a download that 404s.
func (s *Store) ClearEventClip(ctx context.Context, id int64) error {
	if _, err := s.exec(ctx, `UPDATE events SET clip_path = '' WHERE id = ?`, id); err != nil {
		return fmt.Errorf("store: clear event clip: %w", err)
	}
	return nil
}
