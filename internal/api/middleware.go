package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/atulcodes/Shared_Notes_App/internal/logging"
	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

// requestInfo is filled in while a request is handled and read by the
// access log when it finishes.
type requestInfo struct{ userID int64 }

type requestInfoKey struct{}

// requestInfoFrom returns the request's info (a throwaway one outside a request).
func requestInfoFrom(ctx context.Context) *requestInfo {
	if ri, ok := ctx.Value(requestInfoKey{}).(*requestInfo); ok {
		return ri
	}
	return &requestInfo{}
}

// validRequestID accepts an upstream X-Request-Id only if it is short and plain.
var validRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func newRequestID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// userHandler is a handler for signed-in users.
type userHandler func(http.ResponseWriter, *http.Request, store.User)

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		// Every log line written while serving the request carries its ID,
		// which is also returned to the client for support requests.
		id := r.Header.Get("X-Request-Id")
		if !validRequestID.MatchString(id) {
			id = newRequestID()
		}
		info := &requestInfo{}
		ctx := context.WithValue(logging.With(r.Context(), slog.String("request_id", id)), requestInfoKey{}, info)
		r = r.WithContext(ctx)
		h := w.Header()
		h.Set("X-Request-Id", id)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; connect-src 'self' ws: wss:; style-src 'self'; img-src 'self' data:")

		// CSRF: state-changing API calls must be JSON (cross-site forms can't
		// send that without a CORS preflight, which we never grant) and the
		// session cookie is SameSite=Lax.
		if strings.HasPrefix(r.URL.Path, "/api/") && (r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch) &&
			!strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			writeErr(w, http.StatusUnsupportedMediaType, "content type must be application/json")
			return
		}
		sw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(sw, r)
		s.accessLog(r, sw.status, time.Since(start), info)
	})
}

// accessLog records one line per request: Info for API calls, Warn for
// server errors, Debug for static files and health checks (noise at Info).
func (s *Server) accessLog(r *http.Request, status int, dur time.Duration, info *requestInfo) {
	level := slog.LevelInfo
	switch {
	case status >= 500:
		level = slog.LevelWarn
	case !strings.HasPrefix(r.URL.Path, "/api/"):
		level = slog.LevelDebug
	}
	attrs := []any{"method", r.Method, "path", r.URL.Path, "status", status,
		"duration_ms", dur.Milliseconds(), "ip", s.clientIP(r)}
	if info.userID != 0 {
		attrs = append(attrs, "user_id", info.userID)
	}
	s.Log.Log(r.Context(), level, "http request", attrs...)
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) { w.status = code; w.ResponseWriter.WriteHeader(code) }

// Unwrap lets http.ResponseController (used by the WebSocket upgrade) reach the hijacker.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *Server) requireUser(fn userHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, err := s.Sessions.User(r)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				s.Log.ErrorContext(r.Context(), "session lookup failed", "err", err)
			}
			writeErr(w, http.StatusUnauthorized, "please sign in")
			return
		}
		requestInfoFrom(r.Context()).userID = u.ID
		r = r.WithContext(logging.With(r.Context(), slog.Int64("user_id", u.ID)))
		fn(w, r, u)
	})
}

// requirePermission lets only users whose type grants p reach fn.
func (s *Server) requirePermission(p rbac.Permission, fn userHandler) http.Handler {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if !u.Can(p) {
			s.Log.InfoContext(r.Context(), "permission denied", "permission", p, "path", r.URL.Path)
			writeErr(w, http.StatusForbidden, "you don't have permission to do that")
			return
		}
		fn(w, r, u)
	})
}

// limited applies the per-IP limit for unauthenticated account endpoints.
func (s *Server) limited(fn http.HandlerFunc) http.HandlerFunc {
	return s.limitedBy(s.authLimiter, fn)
}

// usernameChecksPerAuthAttempt sizes the username-check budget relative to
// AUTH_RATE_PER_MIN (default 10 → 60 checks per IP per minute).
const usernameChecksPerAuthAttempt = 6

func (s *Server) limitedBy(l *ipLimiter, fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !l.allow(s.clientIP(r)) {
			s.Log.WarnContext(r.Context(), "rate limit hit", "path", r.URL.Path, "ip", s.clientIP(r))
			writeErr(w, http.StatusTooManyRequests, "too many attempts, try again in a minute")
			return
		}
		fn(w, r)
	}
}

// clientIP is the caller's address. Behind a trusted proxy (e.g. AWS ALB) it is
// the last X-Forwarded-For entry, which the proxy itself appended.
func (s *Server) clientIP(r *http.Request) string {
	if s.Options.TrustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
