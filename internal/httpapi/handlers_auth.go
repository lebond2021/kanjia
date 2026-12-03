package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"kanjia/internal/auth"
	"kanjia/internal/store"
)

type loginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	// Code is the six-digit authenticator value; only needed when the account
	// has TOTP enabled.
	Code string `json:"code"`
}

type loginResp struct {
	Token              string `json:"token"`
	Username           string `json:"username"`
	MustChangePassword bool   `json:"must_change_password"`
	Role               string `json:"role"`
}

type statusResp struct {
	Authenticated      bool   `json:"authenticated"`
	Bootstrapped       bool   `json:"bootstrapped"`
	Username           string `json:"username,omitempty"`
	MustChangePassword bool   `json:"must_change_password"`
	// Role lets the UI hide admin-only sections instead of showing buttons that
	// answer 403.
	Role string `json:"role,omitempty"`
}

type passwordReq struct {
	Old string `json:"old"`
	New string `json:"new"`
}

// handleAuthStatus tells the frontend whether to show setup, login or the app.
func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	resp := statusResp{}
	if n, err := s.d.Store.CountUsers(r.Context()); err == nil {
		resp.Bootstrapped = n > 0
	}
	if p, err := s.d.Auth.Validate(r.Context(), bearerFrom(r)); err == nil {
		resp.Authenticated = true
		resp.Username = p.Username
		resp.MustChangePassword = p.MustChangePassword
		resp.Role = p.Role
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleLogin exchanges credentials for a session token and sets the cookie the
// browser UI uses.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || req.Password == "" {
		writeErr(w, errBadRequest("username and password are required"))
		return
	}
	ip := clientIP(r, s.d.Cfg.HTTP.TrustProxy)
	secret, p, err := s.d.Auth.Login(r.Context(), req.Username, req.Password, req.Code, ip)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrLocked):
			writeJSON(w, http.StatusTooManyRequests, errorBody{Error: err.Error(), Code: "locked"})
		case errors.Is(err, auth.ErrTOTPRequired):
			// Password was right; the browser shows the code field instead of
			// an error message.
			writeJSON(w, http.StatusUnauthorized, errorBody{Error: "需要动态验证码", Code: "totp_required"})
		case errors.Is(err, auth.ErrTOTPInvalid):
			writeJSON(w, http.StatusUnauthorized, errorBody{Error: "动态验证码不正确", Code: "totp_invalid"})
		case errors.Is(err, auth.ErrInvalidCredentials):
			writeErr(w, errUnauthorized("invalid username or password"))
		default:
			s.d.Log.Error("login failed", "err", err)
			writeErr(w, err)
		}
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "kanjia_session",
		Value:    secret,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(auth.SessionTTL.Seconds()),
	})
	writeJSON(w, http.StatusOK, loginResp{
		Token:              secret,
		Username:           p.Username,
		MustChangePassword: p.MustChangePassword,
		Role:               p.Role,
	})
}

// handleLogout revokes the presented token.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	secret := bearerFrom(r)
	if err := s.d.Auth.Logout(r.Context(), secret); err != nil {
		s.d.Log.Warn("logout", "err", err)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "kanjia_session",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	if p, ok := principalFrom(r.Context()); ok {
		_ = s.d.Store.Audit(r.Context(), p.Username, "logout", "", clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleChangePassword rotates the administrator password.
func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var req passwordReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	p, ok := principalFrom(r.Context())
	if !ok {
		writeErr(w, errUnauthorized("missing token"))
		return
	}
	err := s.d.Auth.ChangePassword(r.Context(), p.Username, req.Old, req.New, p.TokenID)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidCredentials):
			writeJSON(w, http.StatusForbidden, errorBody{Error: "current password is wrong", Code: "bad_password"})
		case errors.Is(err, store.ErrNotFound):
			writeErr(w, errUnauthorized("unknown account"))
		default:
			writeErr(w, errBadRequest(err.Error()))
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
