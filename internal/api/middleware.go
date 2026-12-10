package api

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

// userHandler is a handler for signed-in users.
type userHandler func(http.ResponseWriter, *http.Request, store.User)

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		h := w.Header()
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
		if r.URL.Path != "/healthz" {
			s.Log.Debug("http", "method", r.Method, "path", r.URL.Path, "status", sw.status, "dur", time.Since(start))
		}
	})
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
				s.Log.Error("session lookup", "err", err)
			}
			writeErr(w, http.StatusUnauthorized, "please sign in")
			return
		}
		fn(w, r, u)
	})
}

// requirePermission lets only users whose type grants p reach fn.
func (s *Server) requirePermission(p rbac.Permission, fn userHandler) http.Handler {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if !u.Can(p) {
			writeErr(w, http.StatusForbidden, "you don't have permission to do that")
			return
		}
		fn(w, r, u)
	})
}

// limited applies the per-IP limit for unauthenticated account endpoints.
func (s *Server) limited(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authLimiter.allow(s.clientIP(r)) {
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
