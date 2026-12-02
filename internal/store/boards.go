package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Board is a shareable, read-only view of a set of lenses. The bearer secret is
// not stored: only its SHA-256 hash lives in the row, exactly like sessions.
type Board struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Layout     string   `json:"layout"`
	Lenses     []string `json:"lenses"`
	ShowEvents bool     `json:"show_events"`
	ExpiresMs  int64    `json:"expires_ms"`
	Enabled    bool     `json:"enabled"`
	CreatedAt  int64    `json:"created_at"`
	LastSeenMs int64    `json:"last_seen_ms"`
}

// CreateBoard inserts a board. hash is the SHA-256 of the share secret.
func (s *Store) CreateBoard(ctx context.Context, b Board, hash []byte) error {
	if b.CreatedAt == 0 {
		b.CreatedAt = time.Now().UnixMilli()
	}
	lenses, err := json.Marshal(b.Lenses)
	if err != nil {
		return fmt.Errorf("store: marshal board lenses: %w", err)
	}
	if len(hash) == 0 {
		return errors.New("store: board token hash required")
	}
	_, err = s.exec(ctx,
		`INSERT INTO boards(id, name, token_hash, layout, lenses_json, show_events, expires_ms, enabled, created_at, last_seen_ms)
		 VALUES (?,?,?,?,?,?,?,?,?,?)`,
		b.ID, b.Name, hash, b.Layout, string(lenses), boolToInt(b.ShowEvents), b.ExpiresMs, boolToInt(b.Enabled), b.CreatedAt, b.LastSeenMs)
	if err != nil {
		return fmt.Errorf("store: create board: %w", err)
	}
	return nil
}

// ListBoards returns every board, newest first.
func (s *Store) ListBoards(ctx context.Context) ([]Board, error) {
	rows, err := s.query(ctx,
		`SELECT id, name, layout, lenses_json, show_events, expires_ms, enabled, created_at, last_seen_ms
		 FROM boards ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("store: list boards: %w", err)
	}
	defer rows.Close()
	var out []Board
	for rows.Next() {
		b, err := scanBoard(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// GetBoard loads one board by id.
func (s *Store) GetBoard(ctx context.Context, id string) (Board, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, name, layout, lenses_json, show_events, expires_ms, enabled, created_at, last_seen_ms
		 FROM boards WHERE id = ?`, id)
	b, err := scanBoard(row)
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, err
}

// FindBoardByToken resolves a board from the SHA-256 of its share secret.
func (s *Store) FindBoardByToken(ctx context.Context, hash []byte) (Board, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, name, layout, lenses_json, show_events, expires_ms, enabled, created_at, last_seen_ms
		 FROM boards WHERE token_hash = ?`, hash)
	b, err := scanBoard(row)
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, err
}

// UpdateBoard replaces the editable fields of a board.
func (s *Store) UpdateBoard(ctx context.Context, b Board) error {
	lenses, err := json.Marshal(b.Lenses)
	if err != nil {
		return fmt.Errorf("store: marshal board lenses: %w", err)
	}
	res, err := s.exec(ctx,
		`UPDATE boards SET name = ?, layout = ?, lenses_json = ?, show_events = ?, expires_ms = ?, enabled = ?
		 WHERE id = ?`,
		b.Name, b.Layout, string(lenses), boolToInt(b.ShowEvents), b.ExpiresMs, boolToInt(b.Enabled), b.ID)
	if err != nil {
		return fmt.Errorf("store: update board: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RotateBoardToken replaces the share secret hash of a board.
func (s *Store) RotateBoardToken(ctx context.Context, id string, hash []byte) error {
	res, err := s.exec(ctx, `UPDATE boards SET token_hash = ? WHERE id = ?`, hash, id)
	if err != nil {
		return fmt.Errorf("store: rotate board token: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteBoard removes a board.
func (s *Store) DeleteBoard(ctx context.Context, id string) error {
	res, err := s.exec(ctx, `DELETE FROM boards WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete board: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// TouchBoard records that a share link was used, throttled to once a minute.
func (s *Store) TouchBoard(ctx context.Context, id string, at int64) error {
	_, err := s.exec(ctx,
		`UPDATE boards SET last_seen_ms = ? WHERE id = ? AND (last_seen_ms = 0 OR last_seen_ms < ?)`,
		at, id, at-60_000)
	return err
}

// CountBoards returns how many boards exist.
func (s *Store) CountBoards(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM boards`).Scan(&n)
	return n, err
}

type boardScanner interface {
	Scan(dest ...any) error
}

func scanBoard(sc boardScanner) (Board, error) {
	var (
		b       Board
		lenses  string
		showEv  int
		enabled int
	)
	if err := sc.Scan(&b.ID, &b.Name, &b.Layout, &lenses, &showEv, &b.ExpiresMs, &enabled, &b.CreatedAt, &b.LastSeenMs); err != nil {
		return b, err
	}
	b.ShowEvents = showEv != 0
	b.Enabled = enabled != 0
	if lenses != "" {
		if err := json.Unmarshal([]byte(lenses), &b.Lenses); err != nil {
			return b, fmt.Errorf("store: unmarshal board lenses: %w", err)
		}
	}
	if b.Lenses == nil {
		b.Lenses = []string{}
	}
	return b, nil
}
