// Package auth owns administrator credentials, bearer tokens and the login
// rate limiter. Tokens are opaque 32-byte secrets; only their SHA-256 hash is
// stored, so a database leak does not hand out sessions.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"kanjia/internal/store"
)

var (
	// ErrInvalidCredentials covers unknown user and wrong password alike.
	ErrInvalidCredentials = errors.New("auth: invalid credentials")
	// ErrLocked means the rate limiter is holding the caller off.
	ErrLocked = errors.New("auth: too many attempts")
	// ErrAlreadyBootstrapped means an administrator already exists.
	ErrAlreadyBootstrapped = errors.New("auth: already bootstrapped")
)

// Token kinds.
const (
	KindSession = "session"
	KindShare   = "share"
	KindRTSP    = "rtsp"
)

// SessionTTL is how long a browser session token stays valid.
const SessionTTL = 30 * 24 * time.Hour

// touchEvery throttles last_used_ms writes.
const touchEvery = 60 * time.Second

// Principal is an authenticated caller.
type Principal struct {
	Username           string
	TokenID            string
	Kind               string
	MustChangePassword bool
	// Scopes is only set for API-key callers ("read" or "write").
	Scopes []string
}

// Service implements login, token issue/validation and password changes.
type Service struct {
	st  *store.Store
	lim *Limiter
	log *slog.Logger
	now func() time.Time
}

// New builds an auth service. The limiter allows 5 failures per 10 minutes and
// then locks the key for 15 minutes.
func New(st *store.Store, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		st:  st,
		lim: NewLimiter(5, 10*time.Minute, 15*time.Minute),
		log: log,
		now: time.Now,
	}
}

// Bootstrap creates the first administrator when the users table is empty.
// The generated password is returned once and also written to
// <data>/initial-admin.txt with mode 0600 for the operator to read.
func (s *Service) Bootstrap(ctx context.Context, initialFile string) (username, password string, created bool, err error) {
	n, err := s.st.CountUsers(ctx)
	if err != nil {
		return "", "", false, err
	}
	if n > 0 {
		return "", "", false, nil
	}
	password = strings.TrimSpace(os.Getenv("KANJIA_INITIAL_PASSWORD"))
	if password == "" {
		password, err = GeneratePassword(16)
		if err != nil {
			return "", "", false, err
		}
	}
	hash, err := HashPassword(password)
	if err != nil {
		return "", "", false, err
	}
	username = "admin"
	u := store.User{
		ID:                 newID(),
		Username:           username,
		PasswordHash:       hash,
		MustChangePassword: true,
	}
	if err := s.st.CreateUser(ctx, u); err != nil {
		return "", "", false, err
	}
	if initialFile != "" {
		if err := writeFile0600(initialFile, fmt.Sprintf("username: %s\npassword: %s\n", username, password)); err != nil {
			s.log.Warn("cannot write initial admin file", "path", initialFile, "err", err)
		}
	}
	_ = s.st.Audit(ctx, username, "bootstrap", "first administrator created", "")
	return username, password, true, nil
}

// Login verifies credentials and issues a session token.
func (s *Service) Login(ctx context.Context, username, password, ip string) (string, Principal, error) {
	key := "login:" + ip
	if ok, wait := s.lim.Allow(key); !ok {
		return "", Principal{}, fmt.Errorf("%w: retry in %s", ErrLocked, wait.Round(time.Second))
	}
	u, err := s.st.GetUserByName(ctx, username)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.lim.Fail(key)
			_ = s.st.Audit(ctx, username, "login.failed", "unknown user", ip)
			return "", Principal{}, ErrInvalidCredentials
		}
		return "", Principal{}, err
	}
	ok, err := VerifyPassword(u.PasswordHash, password)
	if err != nil {
		return "", Principal{}, err
	}
	if !ok {
		s.lim.Fail(key)
		_ = s.st.Audit(ctx, username, "login.failed", "bad password", ip)
		return "", Principal{}, ErrInvalidCredentials
	}
	s.lim.Reset(key)

	secret, tok, err := s.issue(ctx, KindSession, u.Username, SessionTTL)
	if err != nil {
		return "", Principal{}, err
	}
	_ = s.st.Audit(ctx, u.Username, "login", "session issued", ip)
	return secret, Principal{
		Username:           u.Username,
		TokenID:            tok.ID,
		Kind:               KindSession,
		MustChangePassword: u.MustChangePassword,
	}, nil
}

// Validate resolves a bearer secret to a principal. It touches last_used_ms at
// most once per minute.
func (s *Service) Validate(ctx context.Context, secret string) (Principal, error) {
	if secret == "" {
		return Principal{}, ErrInvalidCredentials
	}
	tok, err := s.st.FindToken(ctx, hashSecret(secret))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Principal{}, ErrInvalidCredentials
		}
		return Principal{}, err
	}
	now := s.now().UnixMilli()
	if tok.ExpiresMs > 0 && now > tok.ExpiresMs {
		_ = s.st.DeleteToken(ctx, tok.ID)
		return Principal{}, ErrInvalidCredentials
	}
	if now-tok.LastUsedMs > touchEvery.Milliseconds() {
		_ = s.st.TouchToken(ctx, tok.ID, now)
	}
	p := Principal{Username: tok.Subject, TokenID: tok.ID, Kind: tok.Kind}
	if tok.Kind == KindSession {
		if u, err := s.st.GetUserByName(ctx, tok.Subject); err == nil {
			p.MustChangePassword = u.MustChangePassword
		}
	}
	return p, nil
}

// Logout revokes one token.
func (s *Service) Logout(ctx context.Context, secret string) error {
	tok, err := s.st.FindToken(ctx, hashSecret(secret))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}
	return s.st.DeleteToken(ctx, tok.ID)
}

// ChangePassword verifies the current password, stores the new hash and revokes
// every session of that user except the one supplied in keepTokenID.
func (s *Service) ChangePassword(ctx context.Context, username, oldPassword, newPassword, keepTokenID string) error {
	u, err := s.st.GetUserByName(ctx, username)
	if err != nil {
		return err
	}
	ok, err := VerifyPassword(u.PasswordHash, oldPassword)
	if err != nil {
		return err
	}
	if !ok {
		return ErrInvalidCredentials
	}
	if len(newPassword) < 10 {
		return errors.New("auth: password must be at least 10 characters")
	}
	hash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}
	if err := s.st.UpdatePassword(ctx, u.ID, hash); err != nil {
		return err
	}
	if err := s.revokeSessions(ctx, username, keepTokenID); err != nil {
		s.log.Warn("revoke sessions", "err", err)
	}
	_ = s.st.Audit(ctx, username, "password.change", "", "")
	return nil
}

func (s *Service) revokeSessions(ctx context.Context, username, keep string) error {
	rows, err := s.st.DB().QueryContext(ctx, `SELECT id FROM tokens WHERE kind = ? AND subject = ?`, KindSession, username)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if id != keep {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		_ = s.st.DeleteToken(ctx, id)
	}
	return nil
}

func (s *Service) issue(ctx context.Context, kind, subject string, ttl time.Duration) (string, store.Token, error) {
	secret, err := newSecret()
	if err != nil {
		return "", store.Token{}, err
	}
	tok := store.Token{
		ID:        newID(),
		Kind:      kind,
		Subject:   subject,
		Hash:      hashSecret(secret),
		CreatedAt: s.now().UnixMilli(),
	}
	if ttl > 0 {
		tok.ExpiresMs = s.now().Add(ttl).UnixMilli()
	}
	if err := s.st.InsertToken(ctx, tok); err != nil {
		return "", store.Token{}, err
	}
	return secret, tok, nil
}

func hashSecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

func newSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("auth: secret: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func newID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("id-%d", time.Now().UnixNano())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func writeFile0600(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o600)
}
