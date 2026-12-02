package store

import (
	"context"
	"fmt"
	"os"
)

// Maintain runs SQLite housekeeping. Retention deletes thousands of rows a day
// from segments/events; without a checkpoint the -wal file keeps the freed
// pages and the database only shrinks after a full restart.
//
// PRAGMA optimize is cheap and only acts on tables that actually need it, so
// this is safe to call on a timer.
func (s *Store) Maintain(ctx context.Context) error {
	if _, err := s.exec(ctx, `PRAGMA optimize`); err != nil {
		return fmt.Errorf("store: optimize: %w", err)
	}
	if _, err := s.exec(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return fmt.Errorf("store: checkpoint: %w", err)
	}
	return nil
}

// Footprint is the on-disk size of the database plus its write-ahead log, which
// is what the operator sees in `du` and what the dashboard reports.
func (s *Store) Footprint() (db, wal int64) {
	if fi, err := os.Stat(s.Path()); err == nil {
		db = fi.Size()
	}
	if fi, err := os.Stat(s.Path() + "-wal"); err == nil {
		wal = fi.Size()
	}
	return db, wal
}
