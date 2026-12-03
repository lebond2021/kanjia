package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"kanjia/internal/auth"
	"kanjia/internal/store"
)

// handleListUsers returns every account. Admins only: the list carries roles and
// TOTP state, which is not a viewer's business.
func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.d.Auth.ListUsers(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	if users == nil {
		users = []store.User{}
	}
	me := ""
	if p, ok := principalFrom(r.Context()); ok {
		me = p.Username
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"users":  users,
		"count":  len(users),
		"me":     me,
		"roles":  []string{store.RoleAdmin, store.RoleViewer},
		"limits": map[string]int{"min_username": 3, "max_username": 32, "min_password": 8},
	})
}

type createUserReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req createUserReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	u, err := s.d.Auth.CreateUser(r.Context(), req.Username, req.Password, req.Role, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	if err != nil {
		writeErr(w, mapUserErr(err))
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "user": u})
}

type patchUserReq struct {
	Role     *string `json:"role"`
	Password *string `json:"password"`
}

func (s *Server) handlePatchUser(w http.ResponseWriter, r *http.Request) {
	var req patchUserReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if req.Role == nil && req.Password == nil {
		writeErr(w, errBadRequest("nothing to change: send role or password"))
		return
	}
	id := r.PathValue("id")
	ip := clientIP(r, s.d.Cfg.HTTP.TrustProxy)

	if req.Password != nil {
		if err := s.d.Auth.ResetPassword(r.Context(), id, *req.Password, ip); err != nil {
			writeErr(w, mapUserErr(err))
			return
		}
	}
	u, err := s.d.Store.GetUserByID(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	if req.Role != nil {
		actor, ok := principalFrom(r.Context())
		if !ok {
			writeErr(w, errUnauthorized("missing token"))
			return
		}
		u, err = s.d.Auth.SetUserRole(r.Context(), actor.Username, id, *req.Role, ip)
		if err != nil {
			writeErr(w, mapUserErr(err))
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": u})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeErr(w, errUnauthorized("missing token"))
		return
	}
	if err := s.d.Auth.DeleteUser(r.Context(), p.Username, r.PathValue("id"), clientIP(r, s.d.Cfg.HTTP.TrustProxy)); err != nil {
		writeErr(w, mapUserErr(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// mapUserErr turns the auth service's sentinel errors into 4xx responses.
func mapUserErr(err error) error {
	switch {
	case errors.Is(err, auth.ErrUserExists):
		return errConflict("this username is taken")
	case errors.Is(err, auth.ErrInvalidRole):
		return errBadRequest("role must be admin or viewer")
	case errors.Is(err, auth.ErrInvalidUsername):
		return errBadRequest("username must be 3-32 characters of letters, digits, dot, dash or underscore")
	case errors.Is(err, auth.ErrWeakPassword):
		return errBadRequest("password must be at least 8 characters")
	case errors.Is(err, auth.ErrLastAdmin):
		return errConflict("this is the last admin; promote another account first")
	case errors.Is(err, auth.ErrSelfEdit):
		return errConflict("this would lock you out of your own account")
	}
	return err
}

// requireAdmin rejects callers that are not admins.
func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		if !ok {
			writeErr(w, errUnauthorized("missing token"))
			return
		}
		if p.Role != store.RoleAdmin {
			writeJSON(w, http.StatusForbidden, errorBody{
				Error: "this account can only read", Code: "read_only",
			})
			return
		}
		next(w, r)
	}
}

// viewerPathAllowed lists the write endpoints a viewer may still call: their own
// session and their own password.
func viewerPathAllowed(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	switch strings.TrimSuffix(r.URL.Path, "/") {
	case "/api/auth/logout", "/api/auth/password", "/api/auth/totp/setup", "/api/auth/totp/enable", "/api/auth/totp/disable":
		return true
	}
	return false
}

