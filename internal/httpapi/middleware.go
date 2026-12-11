package httpapi

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"kanjia/internal/auth"
)

type ctxKey int

const ctxKeyPrincipal ctxKey = 1

// principalFrom returns the authenticated caller, if any.
func principalFrom(ctx context.Context) (auth.Principal, bool) {
	p, ok := ctx.Value(ctxKeyPrincipal).(auth.Principal)
	return p, ok
}

// chain applies middleware in the order given (first is outermost).
func chain(h http.Handler, mw ...func(http.Handler) http.Handler) http.Handler {
	for i := len(mw) - 1; i >= 0; i-- {
		h = mw[i](h)
	}
	return h
}

// recoverer turns a panic into a 500 instead of killing the connection.
func recoverer(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if v := recover(); v != nil {
					log.Error("panic serving request", "method", r.Method, "path", r.URL.Path, "panic", v)
					writeJSON(w, http.StatusInternalServerError, errorBody{Error: "internal error", Code: "internal"})
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// statusRecorder captures the response code for the access log.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
	// err is the error a handler passed to writeErr, so the access log can say
	// why a 500 happened instead of only that it happened.
	err error
}

// SetError lets writeErr attach the cause without every handler taking a
// logger. The access log reads it after the handler returns.
func (s *statusRecorder) SetError(err error) {
	if s.err == nil {
		s.err = err
	}
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(b)
	s.bytes += int64(n)
	return n, err
}

// Flush forwards to the wrapped writer. Without this the recorder would hide
// http.Flusher and every streaming handler (SSE, MJPEG preview) would see a
// writer that cannot flush.
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// statusLevel decides how loud one request should be.
//
// The preview endpoint answers 503 preview_not_ready for a lens that simply has
// no frame yet — a normal state for a camera that is neither recording nor
// detecting (KJ-R16-004). Logging that as an error made a healthy system with
// three idle lenses report four ERRORs after every restart, which is exactly
// the noise that hides a real fault.
func statusLevel(status int, path string) slog.Level {
	if status == http.StatusServiceUnavailable && path == "/api/preview" {
		return slog.LevelInfo
	}
	switch {
	case status >= 500:
		return slog.LevelError
	case status >= 400 && status != statusClientClosed:
		return slog.LevelWarn
	}
	return slog.LevelDebug
}

// logger writes one line per request. Only problems are visible by default:
// 5xx at error (with the handler's own error text), 4xx at warn, and everything
// else at debug. Before this, 11k INFO lines a day buried the two real errors.
func logger(log *slog.Logger, trustProxy bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w}
			next.ServeHTTP(rec, r)
			if rec.status == 0 {
				rec.status = http.StatusOK
			}
			lvl := statusLevel(rec.status, r.URL.Path)
			args := []any{
				"method", r.Method,
				"path", r.URL.Path,
				"status", rec.status,
				"bytes", rec.bytes,
				"ms", time.Since(start).Milliseconds(),
				"ip", clientIP(r, trustProxy),
			}
			if rec.err != nil {
				args = append(args, "err", rec.err.Error())
			}
			// A failed request is only diagnosable with its parameters. Logging
			// them for every 200 would bury the log in camera ids, so this is
			// 4xx/5xx only, and values that must never be written are replaced.
			if rec.status >= 400 {
				if q := queryForLog(r.URL.RawQuery); q != "" {
					args = append(args, "query", q)
				}
			}
			log.Log(r.Context(), lvl, "http", args...)
		})
	}
}

// commonHeaders sets the security headers we keep on every response.
//
// The policy below is Report-Only on purpose. The web app builds its DOM at
// runtime (innerHTML in the views), plays media through blob: URLs and fetches
// segments with XHR, and a policy that is enforced before those paths are
// verified breaks the player in a way that only shows up in front of a camera.
// Report-Only keeps the browser from acting on it while still surfacing every
// resource that a future enforcing policy would block; the console reports are
// the evidence needed to tighten it.
const contentSecurityPolicy = "default-src 'self'; " +
	"script-src 'self'; " +
	"style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; " +
	"media-src 'self' blob:; " +
	"connect-src 'self' ws: wss:; " +
	"worker-src 'self' blob:; " +
	"object-src 'none'; " +
	"base-uri 'self'; " +
	"form-action 'self'; " +
	"frame-ancestors 'self'"

func commonHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy-Report-Only", contentSecurityPolicy)
		// None of these are used by the UI; saying so keeps a compromised page
		// from asking for them.
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		next.ServeHTTP(w, r)
	})
}

// requireAuth admits a request carrying a valid bearer token and stores the
// principal in the request context. Machine credentials (kj_...) are resolved
// against the apikeys table and limited by scope.
func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		secret := bearerFrom(r)
		if secret == "" {
			writeErr(w, errUnauthorized("missing token"))
			return
		}
		var p auth.Principal
		if strings.HasPrefix(secret, APIKeyPrefix) {
			var ok bool
			p, ok = s.principalFromAPIKey(r.Context(), secret)
			if !ok {
				writeErr(w, errUnauthorized("invalid api key"))
				return
			}
			if !apiKeyAllows(p.Scopes, r.Method) {
				writeJSON(w, http.StatusForbidden, errorBody{
					Error: "this api key is read-only", Code: "read_only",
				})
				return
			}
		} else {
			var err error
			p, err = s.d.Auth.Validate(r.Context(), secret)
			if err != nil {
				s.d.Log.Warn("auth: validate failed", "path", r.URL.Path, "err", err)
				writeErr(w, errUnauthorized("invalid or expired token"))
				return
			}
		}
		// A user flagged must_change_password may only read status/password.
		if p.MustChangePassword && !passwordPathAllowed(r) {
			writeJSON(w, http.StatusForbidden, errorBody{
				Error: "password change required", Code: "password_change_required",
			})
			return
		}
		// A viewer reads everything and changes nothing. Their own session and
		// password stay writable, otherwise they could never fix a
		// forced password change or log out.
		if p.IsViewer() && !viewerPathAllowed(r) {
			writeJSON(w, http.StatusForbidden, errorBody{
				Error: "this account can only read", Code: "read_only",
			})
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKeyPrincipal, p)))
	}
}

func passwordPathAllowed(r *http.Request) bool {
	switch r.URL.Path {
	case "/api/auth/status", "/api/auth/logout", "/api/auth/password", "/api/health", "/api/version":
		return true
	}
	return false
}

// bearerFrom extracts a token from the Authorization header, the session cookie
// or the `t` query parameter (the latter only for media endpoints, which cannot
// set headers on <video> requests).
func bearerFrom(r *http.Request) string {
	if k := apiKeyFromHeader(r); k != "" {
		return k
	}
	if h := r.Header.Get("Authorization"); h != "" {
		if v, ok := strings.CutPrefix(h, "Bearer "); ok {
			return strings.TrimSpace(v)
		}
	}
	if c, err := r.Cookie("kanjia_session"); err == nil && c.Value != "" {
		return c.Value
	}
	// Media elements cannot send an Authorization header, so a query token is
	// accepted for the endpoints the frontend feeds straight into <video>/<img>.
	if strings.HasPrefix(r.URL.Path, "/media/") || strings.HasPrefix(r.URL.Path, "/api/live/") ||
		strings.HasPrefix(r.URL.Path, "/hls/") || strings.HasPrefix(r.URL.Path, "/api/events/") ||
		strings.HasPrefix(r.URL.Path, "/api/thumbs/") ||
		strings.HasPrefix(r.URL.Path, "/api/preview") || strings.HasPrefix(r.URL.Path, "/api/export") {
		if v := r.URL.Query().Get("t"); v != "" {
			return v
		}
	}
	return ""
}

// clientIP resolves the caller address, trusting X-Forwarded-For only when the
// operator opted in (behind the fnOS gateway).
func clientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			if first, _, ok := strings.Cut(xff, ","); ok {
				return strings.TrimSpace(first)
			}
			return strings.TrimSpace(xff)
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// queryForLog renders a failed request's parameters for the access log: the
// shape is what makes a 400 diagnosable, and the values that must never reach a
// file (a bearer token, a password, a one-time code) are replaced first.
func queryForLog(raw string) string {
	if raw == "" {
		return ""
	}
	vals, err := url.ParseQuery(raw)
	if err != nil {
		return ""
	}
	out := url.Values{}
	for k, v := range vals {
		if sensitiveQueryKey(k) {
			out.Set(k, "redacted")
			continue
		}
		joined := strings.Join(v, ",")
		// An SDP offer is kilobytes; the length is the useful part.
		if len(joined) > 120 {
			joined = joined[:120] + "..."
		}
		out.Set(k, joined)
	}
	return out.Encode()
}

func sensitiveQueryKey(k string) bool {
	switch strings.ToLower(k) {
	case "t", "token", "access_token", "refresh_token", "password", "pass", "passwd",
		"code", "secret", "api_key", "apikey", "signature", "sig":
		return true
	}
	return false
}
