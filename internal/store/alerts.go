package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Alert is one operational problem. Alerts fold by (kind, subject): a camera
// that stays offline for an hour is one row with count=60, not sixty rows.
type Alert struct {
	ID         int64  `json:"id"`
	Kind       string `json:"kind"`
	Subject    string `json:"subject"`
	Detail     string `json:"detail"`
	FirstMS    int64  `json:"first_ms"`
	LastMS     int64  `json:"last_ms"`
	Count      int    `json:"count"`
	AckMS      int64  `json:"ack_ms"`
	ResolvedMS int64  `json:"resolved_ms"`
	// ResolvedNote says why the row closed. It is empty for the ordinary
	// "the condition is gone" paths; a deleted subject writes a reason there so
	// history cannot be mistaken for a recovery.
	ResolvedNote string `json:"resolved_note"`
}

const alertColumns = `id, kind, subject, detail, first_ms, last_ms, count, ack_ms, resolved_ms, resolved_note`

// AlertFilter narrows ListAlerts.
type AlertFilter struct {
	Open   bool
	Kind   string
	Limit  int
	Offset int
}

func scanAlert(row interface{ Scan(...any) error }) (Alert, error) {
	var a Alert
	err := row.Scan(&a.ID, &a.Kind, &a.Subject, &a.Detail, &a.FirstMS, &a.LastMS,
		&a.Count, &a.AckMS, &a.ResolvedMS, &a.ResolvedNote)
	return a, err
}

// RaiseAlert opens the alert for (kind, subject) or refreshes it, and reports
// whether this call created the row. The created flag is what the notifier
// uses: an alert that keeps firing must not page on every check.
func (s *Store) RaiseAlert(ctx context.Context, a Alert) (Alert, bool, error) {
	if a.Kind == "" {
		return Alert{}, false, errors.New("store: alert kind is required")
	}
	if a.LastMS == 0 {
		a.LastMS = time.Now().UnixMilli()
	}
	if a.FirstMS == 0 {
		a.FirstMS = a.LastMS
	}
	created := false
	err := s.writeTx(ctx, "raise alert", func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
			UPDATE alerts SET detail = ?, last_ms = ?, count = count + 1
			 WHERE kind = ? AND subject = ? AND resolved_ms = 0`,
			a.Detail, a.LastMS, a.Kind, a.Subject)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err == nil && n > 0 {
			return nil
		}
		res, err = tx.ExecContext(ctx, `
			INSERT INTO alerts (kind, subject, detail, first_ms, last_ms, count)
			VALUES (?,?,?,?,?,1)`,
			a.Kind, a.Subject, a.Detail, a.FirstMS, a.LastMS)
		if err != nil {
			return err
		}
		a.ID, _ = res.LastInsertId()
		created = true
		return nil
	})
	if err != nil {
		return Alert{}, false, fmt.Errorf("store: raise alert: %w", err)
	}
	got, err := s.OpenAlert(ctx, a.Kind, a.Subject)
	if err != nil {
		return Alert{}, created, err
	}
	return got, created, nil
}

// OpenAlert loads the unresolved alert for (kind, subject).
func (s *Store) OpenAlert(ctx context.Context, kind, subject string) (Alert, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+alertColumns+`
		 FROM alerts WHERE kind = ? AND subject = ? AND resolved_ms = 0
		 ORDER BY id DESC LIMIT 1`, kind, subject)
	a, err := scanAlert(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Alert{}, ErrNotFound
	}
	return a, err
}

// ResolveAlert closes the open alert for (kind, subject). It reports whether a
// row was actually closed so callers can log the recovery once.
func (s *Store) ResolveAlert(ctx context.Context, kind, subject string, atMS int64) (bool, error) {
	if atMS == 0 {
		atMS = time.Now().UnixMilli()
	}
	res, err := s.exec(ctx, `
		UPDATE alerts SET resolved_ms = ?
		 WHERE kind = ? AND subject = ? AND resolved_ms = 0`, atMS, kind, subject)
	if err != nil {
		return false, fmt.Errorf("store: resolve alert: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ResolveAlertsForSubject closes every open alert of one kind for a subject and
// records why, in one statement. It carries a reason because "the condition is
// gone" and "the subject no longer exists" are different endings: the first is a
// recovery, the second is history that must not be read as one. Only open rows
// are touched (resolved_ms = 0) and nothing is deleted, so first_ms and count
// survive.
//
// It reports how many rows it closed, which lets a caller log the cleanup once
// instead of on every delete.
func (s *Store) ResolveAlertsForSubject(ctx context.Context, kind, subject string, atMS int64, note string) (int64, error) {
	if strings.TrimSpace(kind) == "" {
		return 0, errors.New("store: resolve alerts: kind is required")
	}
	if strings.TrimSpace(subject) == "" {
		return 0, errors.New("store: resolve alerts: subject is required")
	}
	if strings.TrimSpace(note) == "" {
		// An unexplained resolution is the very thing this function exists to
		// prevent, so an empty note is a bug in the caller, not a default.
		return 0, errors.New("store: resolve alerts: note is required")
	}
	if atMS == 0 {
		atMS = time.Now().UnixMilli()
	}
	res, err := s.exec(ctx, `
		UPDATE alerts SET resolved_ms = ?, resolved_note = ?
		 WHERE kind = ? AND subject = ? AND resolved_ms = 0`, atMS, note, kind, subject)
	if err != nil {
		return 0, fmt.Errorf("store: resolve alerts for subject: %w", err)
	}
	return res.RowsAffected()
}


func (s *Store) ListAlerts(ctx context.Context, f AlertFilter) ([]Alert, error) {
	q := `SELECT ` + alertColumns + ` FROM alerts`
	var where []string
	var args []any
	if f.Open {
		where = append(where, "resolved_ms = 0")
	}
	if f.Kind != "" {
		where = append(where, "kind = ?")
		args = append(args, f.Kind)
	}
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q += " ORDER BY resolved_ms = 0 DESC, last_ms DESC LIMIT ? OFFSET ?"
	args = append(args, limit, f.Offset)

	rows, err := s.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Alert
	for rows.Next() {
		a, err := scanAlert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AckAlert marks an alert as seen. Acknowledging keeps it in the open list: the
// condition is still there, the operator only said "I know".
func (s *Store) AckAlert(ctx context.Context, id int64, atMS int64) error {
	if atMS == 0 {
		atMS = time.Now().UnixMilli()
	}
	res, err := s.exec(ctx, `UPDATE alerts SET ack_ms = ? WHERE id = ?`, atMS, id)
	if err != nil {
		return fmt.Errorf("store: ack alert: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrNotFound
	}
	return nil
}

// PruneAlerts drops resolved alerts older than the cutoff.
func (s *Store) PruneAlerts(ctx context.Context, beforeMS int64) (int64, error) {
	res, err := s.exec(ctx, `DELETE FROM alerts WHERE resolved_ms > 0 AND resolved_ms < ?`, beforeMS)
	if err != nil {
		return 0, fmt.Errorf("store: prune alerts: %w", err)
	}
	return res.RowsAffected()
}

// CountOpenAlerts returns how many alerts are still open, which the dashboard
// badge polls.
func (s *Store) CountOpenAlerts(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM alerts WHERE resolved_ms = 0`).Scan(&n)
	return n, err
}
