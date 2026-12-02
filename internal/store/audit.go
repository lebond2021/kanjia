package store

import (
	"context"
	"fmt"
	"time"
)

// AuditEntry is one row of the audit trail.
type AuditEntry struct {
	ID     int64  `json:"id"`
	TSMS   int64  `json:"ts_ms"`
	Actor  string `json:"actor"`
	Action string `json:"action"`
	Detail string `json:"detail"`
	IP     string `json:"ip"`
}

// ListAudit returns the newest rows first.
func (s *Store) ListAudit(ctx context.Context, limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.query(ctx,
		`SELECT id, ts_ms, actor, action, detail, ip FROM audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list audit: %w", err)
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.TSMS, &e.Actor, &e.Action, &e.Detail, &e.IP); err != nil {
			return nil, fmt.Errorf("store: scan audit: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AuditSince returns rows newer than the given timestamp.
func (s *Store) AuditSince(ctx context.Context, sinceMS int64, limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	rows, err := s.query(ctx,
		`SELECT id, ts_ms, actor, action, detail, ip FROM audit WHERE ts_ms >= ? ORDER BY id DESC LIMIT ?`,
		sinceMS, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list audit since: %w", err)
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.TSMS, &e.Actor, &e.Action, &e.Detail, &e.IP); err != nil {
			return nil, fmt.Errorf("store: scan audit: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// nowMS is a small helper for tests and callers that need the same clock.
func nowMS() int64 { return time.Now().UnixMilli() }
