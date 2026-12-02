package store

import (
	"context"
	"fmt"
)

// Stats is a cheap snapshot of table sizes, used by the dashboard and by
// diagnostics output.
type Stats struct {
	Cameras  int `json:"cameras"`
	Lenses   int `json:"lenses"`
	Segments int `json:"segments"`
	Events   int `json:"events"`
	Users    int `json:"users"`
}

// Counts returns row counts for the tables the UI cares about.
func (s *Store) Counts(ctx context.Context) (Stats, error) {
	var st Stats
	pairs := []struct {
		q   string
		dst *int
	}{
		{`SELECT COUNT(1) FROM cameras`, &st.Cameras},
		{`SELECT COUNT(1) FROM lenses`, &st.Lenses},
		{`SELECT COUNT(1) FROM segments`, &st.Segments},
		{`SELECT COUNT(1) FROM events`, &st.Events},
		{`SELECT COUNT(1) FROM users`, &st.Users},
	}
	for _, p := range pairs {
		if err := s.db.QueryRowContext(ctx, p.q).Scan(p.dst); err != nil {
			return st, fmt.Errorf("store: count: %w", err)
		}
	}
	return st, nil
}
