package auth

import (
	"context"
	"errors"
	"strings"

	"kanjia/internal/store"
)

// Errors the user-management endpoints translate into 4xx responses.
var (
	ErrUserExists      = errors.New("auth: user already exists")
	ErrInvalidRole     = errors.New("auth: unknown role")
	ErrInvalidUsername = errors.New("auth: username must be 3-32 characters of letters, digits, dot, dash or underscore")
	ErrWeakPassword    = errors.New("auth: password must be at least 8 characters")
	ErrLastAdmin       = errors.New("auth: the last admin cannot be demoted or deleted")
	ErrSelfEdit        = errors.New("auth: this would lock you out of your own account")
)

const (
	minUsernameLen = 3
	maxUsernameLen = 32
	minPasswordLen = 8
)

func validUsername(name string) bool {
	if len(name) < minUsernameLen || len(name) > maxUsernameLen {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// ListUsers returns every account without secrets.
func (s *Service) ListUsers(ctx context.Context) ([]store.User, error) {
	return s.st.ListUsers(ctx)
}

// CreateUser adds an account. New accounts must change the password on first
// login, so an admin never has to hand out a password that stays valid.
func (s *Service) CreateUser(ctx context.Context, username, password, role, ip string) (store.User, error) {
	username = strings.TrimSpace(username)
	if !validUsername(username) {
		return store.User{}, ErrInvalidUsername
	}
	if len(password) < minPasswordLen {
		return store.User{}, ErrWeakPassword
	}
	if role == "" {
		role = store.RoleViewer
	}
	if !store.ValidRole(role) {
		return store.User{}, ErrInvalidRole
	}
	if _, err := s.st.GetUserByName(ctx, username); err == nil {
		return store.User{}, ErrUserExists
	} else if !errors.Is(err, store.ErrNotFound) {
		return store.User{}, err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return store.User{}, err
	}
	u := store.User{
		ID:                 newID(),
		Username:           username,
		PasswordHash:       hash,
		MustChangePassword: true,
		Role:               role,
	}
	if err := s.st.CreateUser(ctx, u); err != nil {
		return store.User{}, err
	}
	_ = s.st.Audit(ctx, username, "user.create", "role "+role+" by "+ip, ip)
	// Read back so the response carries the timestamps the row actually has.
	if got, err := s.st.GetUserByID(ctx, u.ID); err == nil {
		return got, nil
	}
	return u, nil
}

// SetUserRole changes a role, refusing to demote the last admin. actorName is
// the caller's own username: demoting yourself is allowed only while another
// admin remains, which the count already covers.
func (s *Service) SetUserRole(ctx context.Context, actorName, id, role, ip string) (store.User, error) {
	if !store.ValidRole(role) {
		return store.User{}, ErrInvalidRole
	}
	u, err := s.st.GetUserByID(ctx, id)
	if err != nil {
		return store.User{}, err
	}
	if u.Role == role {
		return u, nil
	}
	if u.Role == store.RoleAdmin {
		n, err := s.st.CountAdmins(ctx)
		if err != nil {
			return store.User{}, err
		}
		if n <= 1 {
			return store.User{}, ErrLastAdmin
		}
	}
	if err := s.st.SetUserRole(ctx, id, role); err != nil {
		return store.User{}, err
	}
	_ = s.st.Audit(ctx, u.Username, "user.role", u.Role+" -> "+role+" by "+ip, ip)
	u.Role = role
	return u, nil
}

// DeleteUser removes an account. You cannot delete yourself, and the last admin
// stays.
func (s *Service) DeleteUser(ctx context.Context, actorName, id, ip string) error {
	u, err := s.st.GetUserByID(ctx, id)
	if err != nil {
		return err
	}
	if u.Username == actorName {
		return ErrSelfEdit
	}
	if u.Role == store.RoleAdmin {
		n, err := s.st.CountAdmins(ctx)
		if err != nil {
			return err
		}
		if n <= 1 {
			return ErrLastAdmin
		}
	}
	if err := s.st.DeleteUser(ctx, id); err != nil {
		return err
	}
	_ = s.st.Audit(ctx, u.Username, "user.delete", "by "+ip, ip)
	return nil
}

// ResetPassword sets another account's password and forces a change on next
// login. Used by an admin; the user's own change goes through ChangePassword.
func (s *Service) ResetPassword(ctx context.Context, id, password, ip string) error {
	if len(password) < minPasswordLen {
		return ErrWeakPassword
	}
	u, err := s.st.GetUserByID(ctx, id)
	if err != nil {
		return err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	if err := s.st.SetUserPassword(ctx, id, hash, true); err != nil {
		return err
	}
	_ = s.st.Audit(ctx, u.Username, "user.password", "reset by "+ip, ip)
	return nil
}

