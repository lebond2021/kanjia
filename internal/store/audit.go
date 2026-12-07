package store

import (
	"context"
	"fmt"
	"strings"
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

// AuditFilter narrows the audit trail. Zero values mean "no constraint";
// BeforeID is the paging cursor (rows with a smaller id), so a page that ends
// mid-second still resumes exactly where it stopped.
type AuditFilter struct {
	Actor    string
	Action   string
	Query    string
	SinceMS  int64
	UntilMS  int64
	BeforeID int64
	Limit    int
}

// ListAuditFiltered returns the newest rows first, with the filter applied in
// SQL. The UI pages through the trail, and pulling a thousand rows to throw
// most of them away in Go would be silly.
func (s *Store) ListAuditFiltered(ctx context.Context, f AuditFilter) ([]AuditEntry, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	var where []string
	var args []any
	if f.Actor != "" {
		where = append(where, "actor = ?")
		args = append(args, f.Actor)
	}
	if f.Action != "" {
		where = append(where, "action = ?")
		args = append(args, f.Action)
	}
	if f.Query != "" {
		where = append(where, "(action LIKE ? OR detail LIKE ?)")
		like := "%" + f.Query + "%"
		args = append(args, like, like)
	}
	if f.SinceMS > 0 {
		where = append(where, "ts_ms >= ?")
		args = append(args, f.SinceMS)
	}
	if f.UntilMS > 0 {
		where = append(where, "ts_ms <= ?")
		args = append(args, f.UntilMS)
	}
	if f.BeforeID > 0 {
		where = append(where, "id < ?")
		args = append(args, f.BeforeID)
	}
	q := `SELECT id, ts_ms, actor, action, detail, ip FROM audit`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY id DESC LIMIT ?"
	args = append(args, f.Limit)

	rows, err := s.query(ctx, q, args...)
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

// AuditActionCount is one entry of the filter dropdown: an action and how
// often it happened.
type AuditActionCount struct {
	Action string `json:"action"`
	Count  int    `json:"count"`
}

// AuditFacets lists the actions and actors present in the trail, so the UI can
// offer real choices instead of a free-text box nobody knows how to fill.
func (s *Store) AuditFacets(ctx context.Context) ([]AuditActionCount, []string, error) {
	rows, err := s.query(ctx,
		`SELECT action, COUNT(*) FROM audit GROUP BY action ORDER BY COUNT(*) DESC, action ASC LIMIT 200`)
	if err != nil {
		return nil, nil, fmt.Errorf("store: audit actions: %w", err)
	}
	defer rows.Close()
	var actions []AuditActionCount
	for rows.Next() {
		var a AuditActionCount
		if err := rows.Scan(&a.Action, &a.Count); err != nil {
			return nil, nil, fmt.Errorf("store: scan audit action: %w", err)
		}
		actions = append(actions, a)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	rows2, err := s.query(ctx, `SELECT actor FROM audit GROUP BY actor ORDER BY actor ASC LIMIT 100`)
	if err != nil {
		return nil, nil, fmt.Errorf("store: audit actors: %w", err)
	}
	defer rows2.Close()
	var actors []string
	for rows2.Next() {
		var a string
		if err := rows2.Scan(&a); err != nil {
			return nil, nil, fmt.Errorf("store: scan audit actor: %w", err)
		}
		actors = append(actors, a)
	}
	return actions, actors, rows2.Err()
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
