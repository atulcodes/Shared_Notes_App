// Package api wires HTTP routes: JSON REST endpoints, the collaboration
// WebSocket and the embedded web client.
package api

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/atulcodes/Shared_Notes_App/internal/auth"
	"github.com/atulcodes/Shared_Notes_App/internal/collab"
	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

type Server struct {
	Store          *store.Store
	Auth           *auth.Service
	Collab         *collab.Manager
	Log            *slog.Logger
	Static         fs.FS
	AllowedOrigins []string
	TrustProxy     bool
	AuthRatePerMin int
	AdminEmails    []string

	authLimiter *ipLimiter
}

func (s *Server) Handler() http.Handler {
	if s.AuthRatePerMin <= 0 {
		s.AuthRatePerMin = 10
	}
	s.authLimiter = newIPLimiter(float64(s.AuthRatePerMin)/60, s.AuthRatePerMin)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)

	mux.HandleFunc("POST /api/auth/register", s.register)
	mux.HandleFunc("POST /api/auth/login", s.login)
	mux.HandleFunc("POST /api/auth/logout", s.logout)
	mux.Handle("GET /api/me", s.requireUser(s.me))

	mux.Handle("GET /api/notes", s.requireUser(s.listNotes))
	mux.Handle("POST /api/notes", s.requireUser(s.createNote))
	mux.Handle("GET /api/notes/{id}", s.requireUser(s.getNote))
	mux.Handle("DELETE /api/notes/{id}", s.requireUser(s.deleteNote))
	mux.Handle("GET /api/notes/{id}/collaborators", s.requireUser(s.listCollaborators))
	mux.Handle("POST /api/notes/{id}/collaborators", s.requireUser(s.addCollaborator))
	mux.Handle("DELETE /api/notes/{id}/collaborators/{userID}", s.requireUser(s.removeCollaborator))
	mux.Handle("GET /api/notes/{id}/ws", s.requireUser(s.collabSocket))

	mux.Handle("GET /api/admin/users", s.requirePermission(rbac.ManageUsers, s.adminListUsers))
	mux.Handle("PATCH /api/admin/users/{userID}", s.requirePermission(rbac.ManageUsers, s.adminUpdateUser))
	mux.Handle("DELETE /api/admin/users/{userID}", s.requirePermission(rbac.ManageUsers, s.adminDeleteUser))
	mux.Handle("GET /api/admin/notes", s.requirePermission(rbac.ManageUsers, s.adminListNotes))

	mux.Handle("/", staticHandler(s.Static))
	return s.middleware(mux)
}

// ---------- middleware ----------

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

func (s *Server) requireUser(fn func(http.ResponseWriter, *http.Request, store.User)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, err := s.Auth.UserFromRequest(r)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				s.Log.Error("session lookup", "err", err)
			}
			writeErr(w, http.StatusUnauthorized, "please sign in")
			return
		}
		fn(w, r.WithContext(auth.WithUser(r.Context(), u)), u)
	})
}

// ---------- handlers: auth ----------

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.Ping(r.Context()); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "openNotes": s.Collab.ActiveHubs()})
}

type credentials struct {
	Email    string `json:"email"`
	Name     string `json:"name"`
	Password string `json:"password"`
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if !s.authLimiter.allow(s.clientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "too many attempts, try again in a minute")
		return
	}
	var c credentials
	if !decode(w, r, &c) {
		return
	}
	c.Email = strings.ToLower(strings.TrimSpace(c.Email))
	c.Name = strings.TrimSpace(c.Name)
	if a, err := mail.ParseAddress(c.Email); err != nil || a.Address != c.Email || len(c.Email) > 254 {
		writeErr(w, http.StatusBadRequest, "enter a valid email address")
		return
	}
	if c.Name == "" || utf8.RuneCountInString(c.Name) > 80 {
		writeErr(w, http.StatusBadRequest, "name must be 1–80 characters")
		return
	}
	if n := utf8.RuneCountInString(c.Password); n < 8 || len(c.Password) > 72 {
		writeErr(w, http.StatusBadRequest, "password must be 8–72 characters")
		return
	}
	hash, err := auth.HashPassword(c.Password)
	if err != nil {
		s.internal(w, "hash password", err)
		return
	}
	userType := rbac.Default
	if slices.Contains(s.AdminEmails, c.Email) {
		userType = rbac.Admin
	}
	u, err := s.Store.CreateUser(r.Context(), c.Email, c.Name, hash, userType)
	if errors.Is(err, store.ErrEmailTaken) {
		writeErr(w, http.StatusConflict, "an account with this email already exists")
		return
	}
	if err != nil {
		s.internal(w, "create user", err)
		return
	}
	if err := s.Auth.StartSession(r.Context(), w, u.ID); err != nil {
		s.internal(w, "start session", err)
		return
	}
	writeJSON(w, http.StatusCreated, meBody(u))
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !s.authLimiter.allow(s.clientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "too many attempts, try again in a minute")
		return
	}
	var c credentials
	if !decode(w, r, &c) {
		return
	}
	u, err := s.Auth.Authenticate(r.Context(), strings.ToLower(strings.TrimSpace(c.Email)), c.Password)
	if errors.Is(err, auth.ErrInvalidCredentials) {
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err != nil {
		s.internal(w, "authenticate", err)
		return
	}
	if err := s.Auth.StartSession(r.Context(), w, u.ID); err != nil {
		s.internal(w, "start session", err)
		return
	}
	writeJSON(w, http.StatusOK, meBody(u))
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if err := s.Auth.EndSession(r.Context(), w, r); err != nil {
		s.internal(w, "end session", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request, u store.User) {
	writeJSON(w, http.StatusOK, meBody(u))
}

// ---------- handlers: notes ----------

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// noteFor loads the note if the user can access it, writing a 404 otherwise
// (also for notes that exist but aren't shared, to avoid leaking existence).
func (s *Server) noteFor(w http.ResponseWriter, r *http.Request, u store.User) (store.NoteMeta, bool) {
	id := r.PathValue("id")
	if !uuidRe.MatchString(id) {
		writeErr(w, http.StatusNotFound, "note not found")
		return store.NoteMeta{}, false
	}
	m, err := s.Store.NoteForUser(r.Context(), id, u)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "note not found")
		return m, false
	}
	if err != nil {
		s.internal(w, "load note", err)
		return m, false
	}
	return m, true
}

func (s *Server) listNotes(w http.ResponseWriter, r *http.Request, u store.User) {
	notes, err := s.Store.ListNotes(r.Context(), u.ID)
	if err != nil {
		s.internal(w, "list notes", err)
		return
	}
	writeJSON(w, http.StatusOK, notes)
}

func (s *Server) createNote(w http.ResponseWriter, r *http.Request, u store.User) {
	id := newUUID()
	if err := s.Store.CreateNote(r.Context(), id, u.ID); err != nil {
		s.internal(w, "create note", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *Server) getNote(w http.ResponseWriter, r *http.Request, u store.User) {
	if m, ok := s.noteFor(w, r, u); ok {
		writeJSON(w, http.StatusOK, m)
	}
}

func (s *Server) deleteNote(w http.ResponseWriter, r *http.Request, u store.User) {
	m, ok := s.noteFor(w, r, u)
	if !ok {
		return
	}
	if !canManage(m, u) {
		writeErr(w, http.StatusForbidden, "only the owner can delete this note")
		return
	}
	s.audit(u, "delete_note", "note", m.ID, "owner", m.OwnerID)
	if err := s.Store.DeleteNote(r.Context(), m.ID); err != nil {
		s.internal(w, "delete note", err)
		return
	}
	s.Collab.Kick(m.ID, 0, "this note was deleted")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listCollaborators(w http.ResponseWriter, r *http.Request, u store.User) {
	m, ok := s.noteFor(w, r, u)
	if !ok {
		return
	}
	cs, err := s.Store.Collaborators(r.Context(), m.ID)
	if err != nil {
		s.internal(w, "list collaborators", err)
		return
	}
	writeJSON(w, http.StatusOK, cs)
}

func (s *Server) addCollaborator(w http.ResponseWriter, r *http.Request, u store.User) {
	m, ok := s.noteFor(w, r, u)
	if !ok {
		return
	}
	if !canManage(m, u) {
		writeErr(w, http.StatusForbidden, "only the owner can share this note")
		return
	}
	var body struct {
		Email string `json:"email"`
	}
	if !decode(w, r, &body) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(body.Email))
	if m.Role == "owner" && email == strings.ToLower(u.Email) {
		writeErr(w, http.StatusBadRequest, "you already own this note")
		return
	}
	c, err := s.Store.AddCollaborator(r.Context(), m.ID, email)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "no user with that email; ask them to register first")
	case errors.Is(err, store.ErrAlreadyShared):
		writeErr(w, http.StatusConflict, "already shared with this user")
	case err != nil:
		s.internal(w, "add collaborator", err)
	default:
		s.audit(u, "share_note", "note", m.ID, "with", c.ID)
		writeJSON(w, http.StatusCreated, c)
	}
}

// removeCollaborator: the owner can remove anyone; an editor can remove themselves (leave).
func (s *Server) removeCollaborator(w http.ResponseWriter, r *http.Request, u store.User) {
	m, ok := s.noteFor(w, r, u)
	if !ok {
		return
	}
	target, err := strconv.ParseInt(r.PathValue("userID"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad user id")
		return
	}
	if !canManage(m, u) && target != u.ID {
		writeErr(w, http.StatusForbidden, "only the owner can remove people")
		return
	}
	if err := s.Store.RemoveCollaborator(r.Context(), m.ID, target); errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "that person is not an editor of this note")
		return
	} else if err != nil {
		s.internal(w, "remove collaborator", err)
		return
	}
	if target != u.ID {
		s.audit(u, "unshare_note", "note", m.ID, "user", target)
	}
	s.kickUnlessAllAccess(r.Context(), m.ID, target, "your access to this note was removed")
	w.WriteHeader(http.StatusNoContent)
}

// ---------- helpers ----------

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) internal(w http.ResponseWriter, what string, err error) {
	s.Log.Error(what, "err", err)
	writeErr(w, http.StatusInternalServerError, "something went wrong")
}

// clientIP is the caller's address. Behind a trusted proxy (e.g. AWS ALB) it is
// the last X-Forwarded-For entry, which the proxy itself appended.
func (s *Server) clientIP(r *http.Request) string {
	if s.TrustProxy {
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

func newUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40 // version 4
	b[8] = b[8]&0x3f | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
