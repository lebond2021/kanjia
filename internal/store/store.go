// Package store is kanjia's persistence layer: SQLite (pure Go driver, WAL) plus
// a small query surface. It owns the schema and its idempotent migration.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("store: not found")

// ErrBusy means a write kept hitting SQLITE_BUSY after every retry. Handlers
// turn it into 503 + Retry-After instead of a bare 500.
var ErrBusy = errors.New("store: busy")

// ErrClosing means the store is shutting down and the write was dropped on
// purpose. Without it those writes surface as "sql: database is closed".
var ErrClosing = errors.New("store: closing")

// Store wraps the database handle.
type Store struct {
	db   *sql.DB
	wdb  *sql.DB // single-connection handle used only for writes
	path string

	// writeMu serialises writes inside this process. SQLite allows a single
	// writer; without the gate the recorder, the AI loop and HTTP handlers all
	// race for it and the losers get SQLITE_BUSY immediately (busy_timeout does
	// not cover SQLITE_BUSY_RECOVERY). wdb then pins those writes to one
	// connection: a second pooled connection writing at the same time is what
	// produced SQLITE_BUSY_SNAPSHOT (517) even with the mutex in place.
	writeMu sync.Mutex
	closing atomic.Bool

	// faceFP maps a model name to the content hash of the file that produced
	// the vectors currently being written. It is set once per engine load and
	// read on every enrollment, so matching only ever compares vectors from the
	// same file. Guarded by faceFPMu; empty means "identity unknown", which
	// keeps the pre-fingerprint behaviour instead of silently quarantining a
	// whole person library.
	faceFPMu sync.RWMutex
	faceFP   map[string]string
	// faceLegacy holds model names whose pre-fingerprint vectors are still
	// allowed to match because nobody has confirmed the file that made them.
	// Same lock as faceFP.
	faceLegacy map[string]bool
}

// User is an administrator account.
type User struct {
	ID                 string `json:"id"`
	Username           string `json:"username"`
	PasswordHash       string `json:"-"`
	MustChangePassword bool   `json:"must_change_password"`
	// TOTPSecret is the base32 seed for the authenticator app; it is never
	// returned to the browser. TOTPEnabled gates the login prompt.
	TOTPSecret  string `json:"-"`
	TOTPEnabled bool   `json:"totp_enabled"`
	// Role is "admin" or "viewer". Viewers may read everything but cannot
	// change anything; the default keeps existing rows working.
	Role      string `json:"role"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// Token is a bearer credential (session, share link or rtsp login).
type Token struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Subject    string `json:"subject"`
	Hash       []byte `json:"-"`
	Label      string `json:"label,omitempty"`
	ExpiresMs  int64  `json:"expires_ms"`
	LastUsedMs int64  `json:"last_used_ms"`
	CreatedAt  int64  `json:"created_at"`
}

// Open opens (creating if needed) the database at path and applies the schema.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("store: mkdir %s: %w", filepath.Dir(path), err)
	}
	dsn := "file:" + path +
		"?_pragma=busy_timeout(5000)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(NORMAL)" +
		"&_pragma=foreign_keys(1)"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open: %w", err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(0)

	// One connection for writes. Pooled connections would each open their own
	// read snapshot, and a write that upgrades a snapshot after another
	// connection committed fails with SQLITE_BUSY_SNAPSHOT — which the busy
	// handler does not retry. Pinning writes to a single connection removes the
	// upgrade path entirely.
	wdb, err := sql.Open("sqlite", dsn)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: open write handle: %w", err)
	}
	wdb.SetMaxOpenConns(1)
	wdb.SetMaxIdleConns(1)
	wdb.SetConnMaxLifetime(0)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		_ = wdb.Close()
		return nil, fmt.Errorf("store: ping: %w", err)
	}
	if err := wdb.PingContext(ctx); err != nil {
		_ = db.Close()
		_ = wdb.Close()
		return nil, fmt.Errorf("store: ping write handle: %w", err)
	}

	s := &Store{db: db, wdb: wdb, path: path}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		_ = wdb.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the database. Writes that arrive afterwards fail with
// ErrClosing instead of the driver's "sql: database is closed".
func (s *Store) Close() error {
	s.closing.Store(true)
	// Wait for the write currently in flight so Close never rips the handle out
	// from under an INSERT that is already inside SQLite.
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.wdb != nil {
		_ = s.wdb.Close()
	}
	return s.db.Close()
}

// Closing reports whether Close has been called.
func (s *Store) Closing() bool { return s.closing.Load() }

// Path returns the database file path.
func (s *Store) Path() string { return s.path }

// DB exposes the raw handle for packages that own their own queries. Writes
// must not go through it: use ExecWrite so they take the write gate.
func (s *Store) DB() *sql.DB { return s.db }

// ExecWrite runs a statement through the write gate and the single write
// connection. It exists for maintenance work (VACUUM INTO, checkpoints) that
// lives outside this package but still takes a real write lock.
func (s *Store) ExecWrite(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return s.exec(ctx, query, args...)
}

func (s *Store) migrate(ctx context.Context) error {
	// The schema runs on the write handle: it is the only connection that is
	// guaranteed to be free at startup, and it keeps the pooled reads from
	// opening a snapshot mid-migration.
	if _, err := s.wdb.ExecContext(ctx, schemaSQL); err != nil {
		return fmt.Errorf("store: migrate: %w", err)
	}
	var v int
	err := s.wdb.QueryRowContext(ctx, `SELECT v FROM schema_version LIMIT 1`).Scan(&v)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := s.wdb.ExecContext(ctx, `INSERT INTO schema_version(v) VALUES (1)`); err != nil {
			return fmt.Errorf("store: seed schema_version: %w", err)
		}
	case err != nil:
		return fmt.Errorf("store: read schema_version: %w", err)
	}

	// schema.sql only creates missing tables; a column added to an existing
	// table needs an explicit ALTER. PRAGMA tells us what the live table has,
	// so this is idempotent and safe to run on every start.
	for _, c := range []struct{ table, column, ddl string }{
		{"users", "totp_secret", `ALTER TABLE users ADD COLUMN totp_secret TEXT NOT NULL DEFAULT ''`},
		{"users", "totp_enabled", `ALTER TABLE users ADD COLUMN totp_enabled INTEGER NOT NULL DEFAULT 0`},
		{"users", "role", `ALTER TABLE users ADD COLUMN role TEXT NOT NULL DEFAULT 'admin'`},
		{"lenses", "record_mode", `ALTER TABLE lenses ADD COLUMN record_mode TEXT NOT NULL DEFAULT ''`},
		{"segments", "archived_at", `ALTER TABLE segments ADD COLUMN archived_at INTEGER NOT NULL DEFAULT 0`},
		{"faces", "model", `ALTER TABLE faces ADD COLUMN model TEXT NOT NULL DEFAULT ''`},
		{"faces", "model_fp", `ALTER TABLE faces ADD COLUMN model_fp TEXT NOT NULL DEFAULT ''`},
		{"face_candidates", "quality", `ALTER TABLE face_candidates ADD COLUMN quality REAL NOT NULL DEFAULT 0`},
		{"face_candidates", "state", `ALTER TABLE face_candidates ADD COLUMN state TEXT NOT NULL DEFAULT ''`},
		{"face_candidates", "seen", `ALTER TABLE face_candidates ADD COLUMN seen INTEGER NOT NULL DEFAULT 1`},
		{"face_candidates", "last_seen_at", `ALTER TABLE face_candidates ADD COLUMN last_seen_at INTEGER NOT NULL DEFAULT 0`},
		{"face_candidates", "vec_hash", `ALTER TABLE face_candidates ADD COLUMN vec_hash TEXT NOT NULL DEFAULT ''`},
		{"events", "face_status", `ALTER TABLE events ADD COLUMN face_status TEXT NOT NULL DEFAULT ''`},
		{"events", "face_scan_ms", `ALTER TABLE events ADD COLUMN face_scan_ms INTEGER NOT NULL DEFAULT 0`},
		{"cameras", "transport", `ALTER TABLE cameras ADD COLUMN transport TEXT NOT NULL DEFAULT 'auto'`},
		{"cameras", "low_bandwidth", `ALTER TABLE cameras ADD COLUMN low_bandwidth INTEGER NOT NULL DEFAULT 0`},
		{"cameras", "audio", `ALTER TABLE cameras ADD COLUMN audio INTEGER NOT NULL DEFAULT -1`},
		{"face_scan_tasks", "claim_token", `ALTER TABLE face_scan_tasks ADD COLUMN claim_token TEXT NOT NULL DEFAULT ''`},
		{"face_scan_tasks", "last_reason", `ALTER TABLE face_scan_tasks ADD COLUMN last_reason TEXT NOT NULL DEFAULT ''`},
		{"segments", "error", `ALTER TABLE segments ADD COLUMN error TEXT NOT NULL DEFAULT ''`},
		{"alerts", "resolved_note", `ALTER TABLE alerts ADD COLUMN resolved_note TEXT NOT NULL DEFAULT ''`},
	} {
		if err := ensureColumn(ctx, s.wdb, c.table, c.column, c.ddl); err != nil {
			return err
		}
	}
	// The queue index changed shape twice: the first version ordered claims by
	// event time, the second was a partial index on state = 'pending' that SQLite
	// refused to use for the claim query. Drop both so an upgraded database ends
	// up with exactly the composite index that schema.sql creates.
	for _, idx := range []string{"idx_face_scan_tasks_ready", "idx_face_scan_tasks_due", "idx_face_scan_tasks_state"} {
		if _, err := s.wdb.ExecContext(ctx, `DROP INDEX IF EXISTS `+idx); err != nil {
			return fmt.Errorf("store: drop stale face scan index %s: %w", idx, err)
		}
	}
	// Faces enrolled before the model column existed are all 128-d SFace
	// vectors, and a float32 blob of 128 values is 512 bytes. Backfilling here
	// keeps them matchable instead of leaving them with an empty model name
	// that no recognizer ever asks for.
	if _, err := s.wdb.ExecContext(ctx,
		`UPDATE faces SET model = 'sface-128' WHERE model = '' AND length(vec) = 512`); err != nil {
		return fmt.Errorf("store: backfill face model: %w", err)
	}
	// The business key of a candidate: same event, same vector, same sighting.
	// Created after the ALTER above so an upgraded database has the column, and
	// partial so the rows written before this round (vec_hash = '') are not
	// collapsed into a single collision.
	if _, err := s.wdb.ExecContext(ctx, `
		CREATE UNIQUE INDEX IF NOT EXISTS idx_face_candidates_event_vec
		    ON face_candidates(event_id, vec_hash) WHERE vec_hash <> ''`); err != nil {
		return fmt.Errorf("store: create face candidate identity index: %w", err)
	}
	return nil
}

// ensureColumn adds a column when PRAGMA table_info does not list it yet.
func ensureColumn(ctx context.Context, db *sql.DB, table, column, ddl string) error {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return fmt.Errorf("store: pragma %s: %w", table, err)
	}
	found := false
	for rows.Next() {
		var (
			cid     int
			name    string
			typ     string
			notNull int
			dflt    sql.NullString
			pk      int
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return fmt.Errorf("store: pragma scan %s: %w", table, err)
		}
		if name == column {
			found = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if found {
		return nil
	}
	if _, err := db.ExecContext(ctx, ddl); err != nil {
		return fmt.Errorf("store: add column %s.%s: %w", table, column, err)
	}
	return nil
}

// ---------- users ----------

// CountUsers returns the number of administrator accounts.
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM users`).Scan(&n)
	return n, err
}

// CreateUser inserts an account.
func (s *Store) CreateUser(ctx context.Context, u User) error {
	now := time.Now().UnixMilli()
	if u.CreatedAt == 0 {
		u.CreatedAt = now
	}
	u.UpdatedAt = now
	if u.Role == "" {
		u.Role = RoleAdmin
	}
	_, err := s.exec(ctx,
		`INSERT INTO users(id, username, password_hash, must_change_password, totp_secret, totp_enabled, role, created_at, updated_at)
		 VALUES (?,?,?,?,?,?,?,?,?)`,
		u.ID, u.Username, u.PasswordHash, boolToInt(u.MustChangePassword),
		u.TOTPSecret, boolToInt(u.TOTPEnabled), u.Role, u.CreatedAt, u.UpdatedAt)
	if err != nil {
		return fmt.Errorf("store: create user: %w", err)
	}
	return nil
}

// GetUserByName loads an account by username.
func (s *Store) GetUserByName(ctx context.Context, name string) (User, error) {
	var u User
	var mustChange, totpOn int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, must_change_password, totp_secret, totp_enabled, role, created_at, updated_at
		 FROM users WHERE username = ?`, name).
		Scan(&u.ID, &u.Username, &u.PasswordHash, &mustChange, &u.TOTPSecret, &totpOn, &u.Role, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	if err != nil {
		return u, fmt.Errorf("store: get user: %w", err)
	}
	u.MustChangePassword = mustChange != 0
	u.TOTPEnabled = totpOn != 0
	return u, nil
}

// SetUserTOTP stores the authenticator seed and switches the second factor on
// or off. An empty secret with enabled=false disables it completely.
func (s *Store) SetUserTOTP(ctx context.Context, userID, secret string, enabled bool) error {
	_, err := s.exec(ctx,
		`UPDATE users SET totp_secret = ?, totp_enabled = ?, updated_at = ? WHERE id = ?`,
		secret, boolToInt(enabled), time.Now().UnixMilli(), userID)
	if err != nil {
		return fmt.Errorf("store: set totp: %w", err)
	}
	return nil
}

// UpdatePassword replaces the password hash and clears the change flag.
func (s *Store) UpdatePassword(ctx context.Context, userID, hash string) error {
	_, err := s.exec(ctx,
		`UPDATE users SET password_hash = ?, must_change_password = 0, updated_at = ? WHERE id = ?`,
		hash, time.Now().UnixMilli(), userID)
	if err != nil {
		return fmt.Errorf("store: update password: %w", err)
	}
	return nil
}

// SetUserPassword replaces the hash and sets the change flag, for an admin
// resetting someone else's account.
func (s *Store) SetUserPassword(ctx context.Context, userID, hash string, mustChange bool) error {
	_, err := s.exec(ctx,
		`UPDATE users SET password_hash = ?, must_change_password = ?, updated_at = ? WHERE id = ?`,
		hash, boolToInt(mustChange), time.Now().UnixMilli(), userID)
	if err != nil {
		return fmt.Errorf("store: set password: %w", err)
	}
	return nil
}

// Role names. A viewer reads everything and changes nothing; an admin does
// both. Stored as text so an unknown value fails loudly at the API boundary
// instead of silently becoming "admin" through an integer default.
const (
	RoleAdmin  = "admin"
	RoleViewer = "viewer"
)

// ValidRole reports whether r is a role the API accepts.
func ValidRole(r string) bool { return r == RoleAdmin || r == RoleViewer }

// ListUsers returns every account, oldest first. Password hashes and TOTP
// seeds are not selected, so the result is safe to hand to the browser.
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, username, must_change_password, totp_enabled, role, created_at, updated_at
		 FROM users ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("store: list users: %w", err)
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var u User
		var mustChange, totpOn int
		if err := rows.Scan(&u.ID, &u.Username, &mustChange, &totpOn, &u.Role, &u.CreatedAt, &u.UpdatedAt); err != nil {
			return nil, fmt.Errorf("store: scan user: %w", err)
		}
		u.MustChangePassword = mustChange != 0
		u.TOTPEnabled = totpOn != 0
		out = append(out, u)
	}
	return out, rows.Err()
}

// GetUserByID loads an account by id (no secrets).
func (s *Store) GetUserByID(ctx context.Context, id string) (User, error) {
	var u User
	var mustChange, totpOn int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, must_change_password, totp_enabled, role, created_at, updated_at
		 FROM users WHERE id = ?`, id).
		Scan(&u.ID, &u.Username, &mustChange, &totpOn, &u.Role, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	if err != nil {
		return u, fmt.Errorf("store: get user by id: %w", err)
	}
	u.MustChangePassword = mustChange != 0
	u.TOTPEnabled = totpOn != 0
	return u, nil
}

// SetUserRole changes an account's role.
func (s *Store) SetUserRole(ctx context.Context, id, role string) error {
	_, err := s.exec(ctx, `UPDATE users SET role = ?, updated_at = ? WHERE id = ?`,
		role, time.Now().UnixMilli(), id)
	if err != nil {
		return fmt.Errorf("store: set role: %w", err)
	}
	return nil
}

// CountAdmins counts accounts that can still change things. Callers use it to
// refuse demoting or deleting the last one.
func (s *Store) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM users WHERE role = ?`, RoleAdmin).Scan(&n)
	return n, err
}

// DeleteUser removes an account and the sessions it holds. The username is the
// token subject, so leaving the tokens behind would keep a deleted user logged
// in until they expired.
func (s *Store) DeleteUser(ctx context.Context, id string) error {
	u, err := s.GetUserByID(ctx, id)
	if err != nil {
		return err
	}
	return s.writeTx(ctx, "delete user", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM tokens WHERE subject = ?`, u.Username); err != nil {
			return fmt.Errorf("store: delete user tokens: %w", err)
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
		if err != nil {
			return fmt.Errorf("store: delete user: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// busyDelays is the backoff schedule for transient SQLITE_BUSY. WAL mode makes
// readers cheap, but a checkpoint (or another process touching the file) can
// still return SQLITE_BUSY immediately — busy_timeout does not cover
// SQLITE_BUSY_RECOVERY, so a single retry-free Exec turns into a 500.
var busyDelays = []time.Duration{20 * time.Millisecond, 50 * time.Millisecond, 150 * time.Millisecond, 400 * time.Millisecond, 900 * time.Millisecond}

// retry runs fn until it succeeds, fails with a non-busy error or runs out of
// attempts. The caller wraps the returned error with its own context.
func (s *Store) retry(ctx context.Context, what string, fn func() error) error {
	var err error
	for i := 0; ; i++ {
		err = fn()
		if err == nil || !isBusy(err) || i >= len(busyDelays) {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("store: %s: %w", what, ctx.Err())
		case <-time.After(busyDelays[i]):
		}
	}
	if err == nil {
		return nil
	}
	if isBusy(err) {
		return fmt.Errorf("%w: %s: %v", ErrBusy, what, err)
	}
	return err
}

// busyRetry is the un-serialised variant, kept for audit records where losing
// the lock race is cheaper than queueing behind the recorder.
func (s *Store) busyRetry(ctx context.Context, what string, fn func() error) error {
	if s.closing.Load() {
		return ErrClosing
	}
	return s.retry(ctx, what, fn)
}

// exec is a drop-in replacement for s.db.ExecContext: it takes the in-process
// write gate and retries SQLITE_BUSY. Every write in this package goes through
// it so one slow INSERT can no longer make another one fail.
func (s *Store) exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if s.closing.Load() {
		return nil, ErrClosing
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var res sql.Result
	err := s.retry(ctx, "write", func() error {
		var e error
		res, e = s.wdb.ExecContext(ctx, query, args...)
		return e
	})
	return res, err
}

// query is the read-side counterpart: reads are not serialised (WAL), but a
// checkpoint can still hand back SQLITE_BUSY on BEGIN.
func (s *Store) query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	var rows *sql.Rows
	err := s.retry(ctx, "query", func() error {
		var e error
		rows, e = s.db.QueryContext(ctx, query, args...)
		return e
	})
	return rows, err
}

// writeTx runs fn inside a transaction, holding the write gate and replaying
// the whole transaction when SQLite reports busy. Replaying is safe because fn
// only ever touches the transaction it is handed.
func (s *Store) writeTx(ctx context.Context, what string, fn func(*sql.Tx) error) error {
	if s.closing.Load() {
		return ErrClosing
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.retry(ctx, what, func() error {
		tx, err := s.wdb.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if err := fn(tx); err != nil {
			_ = tx.Rollback()
			return err
		}
		return tx.Commit()
	})
}

func isBusy(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "sqlite_busy") ||
		strings.Contains(msg, "database table is locked")
}

// ---------- tokens ----------

// InsertToken stores a bearer token (hash only).
func (s *Store) InsertToken(ctx context.Context, t Token) error {
	if t.CreatedAt == 0 {
		t.CreatedAt = time.Now().UnixMilli()
	}
	_, err := s.exec(ctx,
		`INSERT INTO tokens(id, kind, subject, hash, label, expires_ms, last_used_ms, created_at)
		 VALUES (?,?,?,?,?,?,?,?)`,
		t.ID, t.Kind, t.Subject, t.Hash, t.Label, t.ExpiresMs, t.LastUsedMs, t.CreatedAt)
	if err != nil {
		return fmt.Errorf("store: insert token: %w", err)
	}
	return nil
}

// FindToken looks a token up by its hash.
//
// The pooled read handle can, under WAL, sit on a snapshot taken before the
// row was committed: a token issued microseconds ago then looks missing and the
// caller is bounced with "invalid or expired". The write handle is a single
// connection that always sees its own commits, so a miss on the pool is
// re-checked there before we call the token invalid.
func (s *Store) FindToken(ctx context.Context, hash []byte) (Token, error) {
	t, err := s.findTokenOn(ctx, s.db, hash)
	if errors.Is(err, ErrNotFound) {
		return s.findTokenOn(ctx, s.wdb, hash)
	}
	return t, err
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Store) findTokenOn(ctx context.Context, q queryer, hash []byte) (Token, error) {
	var t Token
	err := q.QueryRowContext(ctx,
		`SELECT id, kind, subject, hash, label, expires_ms, last_used_ms, created_at
		 FROM tokens WHERE hash = ?`, hash).
		Scan(&t.ID, &t.Kind, &t.Subject, &t.Hash, &t.Label, &t.ExpiresMs, &t.LastUsedMs, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, fmt.Errorf("store: find token: %w", err)
	}
	return t, nil
}

// TouchToken records token usage.
func (s *Store) TouchToken(ctx context.Context, id string, at int64) error {
	_, err := s.exec(ctx, `UPDATE tokens SET last_used_ms = ? WHERE id = ?`, at, id)
	return err
}

// ListTokens returns a subject's tokens of one kind, newest first. The session
// list uses it; the hash column is never selected, so the caller cannot leak a
// usable secret.
func (s *Store) ListTokens(ctx context.Context, subject, kind string, limit int) ([]Token, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.query(ctx,
		`SELECT id, kind, subject, label, expires_ms, last_used_ms, created_at
		 FROM tokens WHERE subject = ? AND kind = ? ORDER BY created_at DESC LIMIT ?`,
		subject, kind, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list tokens: %w", err)
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		var t Token
		if err := rows.Scan(&t.ID, &t.Kind, &t.Subject, &t.Label, &t.ExpiresMs, &t.LastUsedMs, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteToken removes one token.
func (s *Store) DeleteToken(ctx context.Context, id string) error {
	_, err := s.exec(ctx, `DELETE FROM tokens WHERE id = ?`, id)
	return err
}

// DeleteExpiredTokens purges tokens past their expiry (expires_ms=0 never expires).
func (s *Store) DeleteExpiredTokens(ctx context.Context, now int64) (int64, error) {
	res, err := s.exec(ctx,
		`DELETE FROM tokens WHERE expires_ms > 0 AND expires_ms < ?`, now)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// TrimTokens keeps only the newest keep tokens of one kind for a subject.
// Every login opens a session, so without this the device list grows forever.
func (s *Store) TrimTokens(ctx context.Context, subject, kind string, keep int) (int64, error) {
	if keep <= 0 {
		return 0, nil
	}
	res, err := s.exec(ctx, `DELETE FROM tokens
		WHERE subject = ? AND kind = ? AND id NOT IN (
			SELECT id FROM tokens WHERE subject = ? AND kind = ?
			ORDER BY created_at DESC, rowid DESC LIMIT ?
		)`, subject, kind, subject, kind, keep)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ---------- settings ----------

// Setting reads a key from the settings table.
func (s *Store) Setting(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("store: get setting: %w", err)
	}
	return v, true, nil
}

// SetSetting upserts a key.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.exec(ctx,
		`INSERT INTO settings(key, value, updated_at) VALUES (?,?,?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, time.Now().UnixMilli())
	if err != nil {
		return fmt.Errorf("store: set setting: %w", err)
	}
	return nil
}

// ---------- audit ----------

// Audit appends an audit record. Failures are returned but never fatal for callers.
// It goes through the write gate too: an ungated connection here used to commit
// in the middle of another connection's statement and turn that statement into
// SQLITE_BUSY_SNAPSHOT.
func (s *Store) Audit(ctx context.Context, actor, action, detail, ip string) error {
	_, err := s.exec(ctx,
		`INSERT INTO audit(ts_ms, actor, action, detail, ip) VALUES (?,?,?,?,?)`,
		time.Now().UnixMilli(), actor, action, detail, ip)
	return err
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
