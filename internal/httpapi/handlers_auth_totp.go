package httpapi

import (
	"errors"
	"net/http"
	"time"

	"kanjia/internal/auth"
	"kanjia/internal/store"
)

type totpEnableReq struct {
	Code string `json:"code"`
}

type totpDisableReq struct {
	Password string `json:"password"`
}

// handleTOTPStatus reports whether the second factor is on.
func (s *Server) handleTOTPStatus(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeErr(w, errUnauthorized("missing token"))
		return
	}
	enabled, pending, err := s.d.Auth.TOTPStatus(r.Context(), p.Username)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": enabled, "pending": pending})
}

// handleTOTPSetup mints a seed. It is stored in the pending state until the
// first code is confirmed, so a half-finished setup cannot lock anyone out.
func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeErr(w, errUnauthorized("missing token"))
		return
	}
	secret, uri, err := s.d.Auth.TOTPBegin(r.Context(), p.Username, "看家 kanjia")
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "secret": secret, "uri": uri})
}

// handleTOTPEnable verifies the first code and switches the factor on.
func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeErr(w, errUnauthorized("missing token"))
		return
	}
	var req totpEnableReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.d.Auth.TOTPEnable(r.Context(), p.Username, req.Code); err != nil {
		if errors.Is(err, auth.ErrTOTPInvalid) {
			writeJSON(w, http.StatusForbidden, errorBody{Error: "动态验证码不正确", Code: "totp_invalid"})
			return
		}
		writeErr(w, errBadRequest(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": true})
}

// handleTOTPDisable removes the second factor after a password check.
func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeErr(w, errUnauthorized("missing token"))
		return
	}
	var req totpDisableReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.d.Auth.TOTPDisable(r.Context(), p.Username, req.Password); err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) {
			writeJSON(w, http.StatusForbidden, errorBody{Error: "密码不正确", Code: "bad_password"})
			return
		}
		writeErr(w, errBadRequest(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": false})
}

type sessionRow struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	CreatedAt  int64  `json:"created_at"`
	LastUsedMS int64  `json:"last_used_ms"`
	ExpiresMS  int64  `json:"expires_ms"`
	Current    bool   `json:"current"`
}

// handleListSessions lists every browser that still holds a session token.
func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeErr(w, errUnauthorized("missing token"))
		return
	}
	toks, err := s.d.Auth.Sessions(r.Context(), p.Username)
	if err != nil {
		writeErr(w, err)
		return
	}
	rows := make([]sessionRow, 0, len(toks))
	now := time.Now().UnixMilli()
	for _, t := range toks {
		if t.ExpiresMs > 0 && t.ExpiresMs < now {
			continue
		}
		rows = append(rows, sessionRow{
			ID: t.ID, Label: t.Label, CreatedAt: t.CreatedAt,
			LastUsedMS: t.LastUsedMs, ExpiresMS: t.ExpiresMs,
			Current: t.ID == p.TokenID,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sessions": rows})
}

// handleRevokeSession drops one other session.
func (s *Server) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeErr(w, errUnauthorized("missing token"))
		return
	}
	id := r.PathValue("id")
	if id == "" {
		writeErr(w, errBadRequest("session id is required"))
		return
	}
	if err := s.d.Auth.RevokeSession(r.Context(), p.Username, id, p.TokenID); err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeErr(w, errNotFound("unknown session"))
		default:
			writeErr(w, errBadRequest(err.Error()))
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
