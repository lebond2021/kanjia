package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// APIKey is a long-lived machine credential. Only the SHA-256 of the full
// secret is stored; the plaintext is shown once at creation.
type APIKey struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Prefix     string   `json:"prefix"`
	Hash       []byte   `json:"-"`
	Scopes     []string `json:"scopes"`
	CreatedAt  int64    `json:"created_at"`
	LastUsedMs int64    `json:"last_used_ms"`
}

// CreateAPIKey inserts a key.
func (s *Store) CreateAPIKey(ctx context.Context, k APIKey, hash []byte) error {
	if k.CreatedAt == 0 {
		k.CreatedAt = time.Now().UnixMilli()
	}
	if len(hash) == 0 {
		return errors.New("store: api key hash required")
	}
	_, err := s.exec(ctx,
		`INSERT INTO apikeys(id, name, prefix, hash, scopes, created_at, last_used_ms)
		 VALUES (?,?,?,?,?,?,?)`,
		k.ID, k.Name, k.Prefix, hash, strings.Join(k.Scopes, ","), k.CreatedAt, k.LastUsedMs)
	if err != nil {
		return fmt.Errorf("store: create api key: %w", err)
	}
	return nil
}

// ListAPIKeys returns every key, newest first.
func (s *Store) ListAPIKeys(ctx context.Context) ([]APIKey, error) {
	rows, err := s.query(ctx,
		`SELECT id, name, prefix, hash, scopes, created_at, last_used_ms
		 FROM apikeys ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("store: list api keys: %w", err)
	}
	defer rows.Close()
	var out []APIKey
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// FindAPIKeyByPrefix loads a key by its public prefix.
func (s *Store) FindAPIKeyByPrefix(ctx context.Context, prefix string) (APIKey, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, name, prefix, hash, scopes, created_at, last_used_ms
		 FROM apikeys WHERE prefix = ?`, prefix)
	k, err := scanAPIKey(row)
	if errors.Is(err, sql.ErrNoRows) {
		return k, ErrNotFound
	}
	return k, err
}

// DeleteAPIKey removes a key.
func (s *Store) DeleteAPIKey(ctx context.Context, id string) error {
	res, err := s.exec(ctx, `DELETE FROM apikeys WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete api key: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// TouchAPIKey records usage, throttled to once a minute.
func (s *Store) TouchAPIKey(ctx context.Context, id string, at int64) error {
	_, err := s.exec(ctx,
		`UPDATE apikeys SET last_used_ms = ? WHERE id = ? AND (last_used_ms = 0 OR last_used_ms < ?)`,
		at, id, at-60_000)
	return err
}

type apiKeyScanner interface {
	Scan(dest ...any) error
}

func scanAPIKey(sc apiKeyScanner) (APIKey, error) {
	var (
		k      APIKey
		scopes string
	)
	if err := sc.Scan(&k.ID, &k.Name, &k.Prefix, &k.Hash, &scopes, &k.CreatedAt, &k.LastUsedMs); err != nil {
		return k, err
	}
	if scopes != "" {
		for _, s := range strings.Split(scopes, ",") {
			if s = strings.TrimSpace(s); s != "" {
				k.Scopes = append(k.Scopes, s)
			}
		}
	}
	if k.Scopes == nil {
		k.Scopes = []string{}
	}
	return k, nil
}
