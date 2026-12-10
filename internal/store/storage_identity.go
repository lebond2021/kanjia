package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// StorageIdentity is the volume the recordings were written to.
//
// It is stored, not derived: the only trustworthy baseline is the one recorded
// while recording worked, and re-deriving it from whatever is mounted now is
// how a wrong disk gets adopted after a reboot.
type StorageIdentity struct {
	Root      string `json:"root"`
	Source    string `json:"source"`
	FSType    string `json:"fstype"`
	MountPoint string `json:"mount_point"`
	Major     int    `json:"major"`
	Minor     int    `json:"minor"`
	UpdatedMS int64  `json:"updated_ms"`
	Note      string `json:"note,omitempty"`
}

// GetStorageIdentity reads the recorded volume of one recordings root.
func (s *Store) GetStorageIdentity(ctx context.Context, root string) (StorageIdentity, bool, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT root, source, fstype, mount_point, major, minor, updated_ms, note
		   FROM storage_identity WHERE root = ?`, root)
	var id StorageIdentity
	err := row.Scan(&id.Root, &id.Source, &id.FSType, &id.MountPoint, &id.Major, &id.Minor, &id.UpdatedMS, &id.Note)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return StorageIdentity{}, false, nil
		}
		return StorageIdentity{}, false, fmt.Errorf("store: storage identity: %w", err)
	}
	return id, true, nil
}

// SaveStorageIdentity records the volume recordings belong on.
func (s *Store) SaveStorageIdentity(ctx context.Context, id StorageIdentity) error {
	_, err := s.exec(ctx,
		`INSERT INTO storage_identity(root, source, fstype, mount_point, major, minor, updated_ms, note)
		 VALUES(?,?,?,?,?,?,?,?)
		 ON CONFLICT(root) DO UPDATE SET source = excluded.source, fstype = excluded.fstype,
		   mount_point = excluded.mount_point, major = excluded.major, minor = excluded.minor,
		   updated_ms = excluded.updated_ms, note = excluded.note`,
		id.Root, id.Source, id.FSType, id.MountPoint, id.Major, id.Minor, id.UpdatedMS, id.Note)
	if err != nil {
		return fmt.Errorf("store: save storage identity: %w", err)
	}
	return nil
}
