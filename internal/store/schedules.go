package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Schedule is a weekly plan window. Days is a Monday-first bitmask (bit 0 =
// Monday … bit 6 = Sunday); StartMin/EndMin are minutes of the local day and may
// wrap past midnight (StartMin > EndMin).
//
// LensID empty means "every lens"; a lens-specific row wins over the global one.
type Schedule struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
	Days      int    `json:"days"`
	StartMin  int    `json:"start_min"`
	EndMin    int    `json:"end_min"`
	LensID    string `json:"lens_id"`
	Motion    bool   `json:"motion"`
	AI        bool   `json:"ai"`
	Notify    bool   `json:"notify"`
	CreatedAt int64  `json:"created_at"`
}

// CreateSchedule inserts a plan window and returns the stored row.
func (s *Store) CreateSchedule(ctx context.Context, v Schedule) (Schedule, error) {
	v.Name = strings.TrimSpace(v.Name)
	if v.Name == "" {
		return Schedule{}, fmt.Errorf("store: schedule name is required")
	}
	v.CreatedAt = nowMS()
	res, err := s.exec(ctx,
		`INSERT INTO schedules(name, enabled, days, start_min, end_min, lens_id, motion, ai, notify, created_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?)`,
		v.Name, boolToInt(v.Enabled), v.Days, v.StartMin, v.EndMin, v.LensID,
		boolToInt(v.Motion), boolToInt(v.AI), boolToInt(v.Notify), v.CreatedAt)
	if err != nil {
		return Schedule{}, fmt.Errorf("store: create schedule: %w", err)
	}
	v.ID, _ = res.LastInsertId()
	return v, nil
}

// ListSchedules returns every plan window ordered by name.
func (s *Store) ListSchedules(ctx context.Context) ([]Schedule, error) {
	rows, err := s.query(ctx,
		`SELECT id, name, enabled, days, start_min, end_min, lens_id, motion, ai, notify, created_at
		 FROM schedules ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, fmt.Errorf("store: list schedules: %w", err)
	}
	defer rows.Close()
	var out []Schedule
	for rows.Next() {
		var v Schedule
		var enabled, motion, ai, notify int
		if err := rows.Scan(&v.ID, &v.Name, &enabled, &v.Days, &v.StartMin, &v.EndMin, &v.LensID,
			&motion, &ai, &notify, &v.CreatedAt); err != nil {
			return nil, fmt.Errorf("store: scan schedule: %w", err)
		}
		v.Enabled, v.Motion, v.AI, v.Notify = enabled != 0, motion != 0, ai != 0, notify != 0
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetSchedule returns one plan window.
func (s *Store) GetSchedule(ctx context.Context, id int64) (Schedule, error) {
	var v Schedule
	var enabled, motion, ai, notify int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, enabled, days, start_min, end_min, lens_id, motion, ai, notify, created_at
		 FROM schedules WHERE id = ?`, id).
		Scan(&v.ID, &v.Name, &enabled, &v.Days, &v.StartMin, &v.EndMin, &v.LensID,
			&motion, &ai, &notify, &v.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Schedule{}, ErrNotFound
	}
	if err != nil {
		return Schedule{}, fmt.Errorf("store: get schedule: %w", err)
	}
	v.Enabled, v.Motion, v.AI, v.Notify = enabled != 0, motion != 0, ai != 0, notify != 0
	return v, nil
}

// UpdateSchedule replaces every mutable field of a plan window.
func (s *Store) UpdateSchedule(ctx context.Context, v Schedule) (Schedule, error) {
	res, err := s.exec(ctx,
		`UPDATE schedules SET name=?, enabled=?, days=?, start_min=?, end_min=?, lens_id=?,
		 motion=?, ai=?, notify=? WHERE id=?`,
		v.Name, boolToInt(v.Enabled), v.Days, v.StartMin, v.EndMin, v.LensID,
		boolToInt(v.Motion), boolToInt(v.AI), boolToInt(v.Notify), v.ID)
	if err != nil {
		return Schedule{}, fmt.Errorf("store: update schedule: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Schedule{}, ErrNotFound
	}
	cur, err := s.GetSchedule(ctx, v.ID)
	if err != nil {
		return Schedule{}, err
	}
	return cur, nil
}

// DeleteSchedule removes a plan window.
func (s *Store) DeleteSchedule(ctx context.Context, id int64) error {
	res, err := s.exec(ctx, `DELETE FROM schedules WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete schedule: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// CountSchedules reports how many plan windows exist.
func (s *Store) CountSchedules(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schedules`).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count schedules: %w", err)
	}
	return n, nil
}
