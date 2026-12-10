// Package api is the HTTP transport: routing, middleware, JSON encoding and
// the collaboration WebSocket. Handlers are thin: they decode input, call a
// service through a small interface declared here, and encode the result.
// Business rules live in the services (auth, notes, admin).
package api

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/atulcodes/Shared_Notes_App/internal/auth"
	"github.com/atulcodes/Shared_Notes_App/internal/collab"
	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

// Accounts registers users and checks credentials.
type Accounts interface {
	Register(ctx context.Context, in auth.Registration) (store.User, error)
	Authenticate(ctx context.Context, username, password string) (store.User, error)
	CheckCredentials(ctx context.Context, username, password string) (store.User, error)
	ChangeEmail(ctx context.Context, u store.User, email, password string) (string, error)
}

// UsernameChecks tells the registration form whether a username is free.
type UsernameChecks interface {
	Check(ctx context.Context, username string) (auth.UsernameCheck, error)
}

// EmailVerification activates accounts and confirms email changes.
type EmailVerification interface {
	SendActivation(ctx context.Context, u store.User) error
	SendEmailChange(ctx context.Context, u store.User, newEmail string) error
	Verify(ctx context.Context, token string) (store.Verified, error)
}

// Sessions manages the session cookie.
type Sessions interface {
	Start(ctx context.Context, w http.ResponseWriter, userID int64) error
	End(ctx context.Context, w http.ResponseWriter, r *http.Request) error
	User(r *http.Request) (store.User, error)
}

// PasswordResets implements forgot/reset password.
type PasswordResets interface {
	RequestReset(ctx context.Context, email string) error
	Reset(ctx context.Context, token, password string) (store.User, error)
}

// Notes implements notes and sharing.
type Notes interface {
	Create(ctx context.Context, u store.User) (string, error)
	List(ctx context.Context, u store.User) ([]store.NoteSummary, error)
	Open(ctx context.Context, u store.User, noteID string) (store.NoteMeta, error)
	Delete(ctx context.Context, u store.User, noteID string) error
	Collaborators(ctx context.Context, u store.User, noteID string) ([]store.Collaborator, error)
	Share(ctx context.Context, u store.User, noteID, username, role string) (store.Collaborator, error)
	SetRole(ctx context.Context, u store.User, noteID string, target int64, role string) (store.Collaborator, error)
	Unshare(ctx context.Context, u store.User, noteID string, target int64) error
}

// Admin implements user and note administration.
type Admin interface {
	ListUsers(ctx context.Context, actor store.User, query string) ([]store.AdminUser, error)
	ListNotes(ctx context.Context, actor store.User, query string) ([]store.AdminNote, error)
	SetUserType(ctx context.Context, actor store.User, target int64, t rbac.UserType) (store.User, error)
	DeleteUser(ctx context.Context, actor store.User, target int64) error
}

// Live is the real-time collaboration engine.
type Live interface {
	Join(ctx context.Context, noteID string, c *collab.Client) (*collab.Hub, error)
	ActiveHubs() int
}

// Health reports whether dependencies (the database) are reachable.
type Health interface {
	Ping(ctx context.Context) error
}

// Options are transport settings.
type Options struct {
	AllowedOrigins []string // extra WebSocket origins
	TrustProxy     bool     // take the client IP from X-Forwarded-For
	AuthRatePerMin int      // unauthenticated account requests per IP per minute
	Version        string   // build version (git commit), reported by /healthz
}

type Server struct {
	Accounts  Accounts
	Usernames UsernameChecks
	Sessions  Sessions
	Resets    PasswordResets
	Verifier  EmailVerification
	Notes     Notes
	Admin     Admin
	Live      Live
	Health    Health
	Static    fs.FS
	Log       *slog.Logger
	Options   Options

	authLimiter     *ipLimiter
	usernameLimiter *ipLimiter
}

func (s *Server) Handler() http.Handler {
	rate := s.Options.AuthRatePerMin
	if rate <= 0 {
		rate = 10
	}
	s.authLimiter = newIPLimiter(float64(rate)/60, rate)
	// The username check runs as the user types (debounced), so it gets a
	// separate, roomier budget that can't use up the login attempts.
	checks := rate * usernameChecksPerAuthAttempt
	s.usernameLimiter = newIPLimiter(float64(checks)/60, checks)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)

	mux.HandleFunc("POST /api/auth/register", s.limited(s.register))
	mux.HandleFunc("GET /api/auth/username-availability", s.limitedBy(s.usernameLimiter, s.usernameAvailability))
	mux.HandleFunc("POST /api/auth/login", s.limited(s.login))
	mux.HandleFunc("POST /api/auth/logout", s.logout)
	mux.HandleFunc("POST /api/auth/forgot", s.limited(s.forgotPassword))
	mux.HandleFunc("POST /api/auth/reset", s.limited(s.resetPassword))
	mux.HandleFunc("POST /api/auth/verify-email", s.limited(s.verifyEmail))
	mux.HandleFunc("POST /api/auth/activation", s.limited(s.resendActivation))
	mux.Handle("GET /api/me", s.requireUser(s.me))
	mux.Handle("PUT /api/me/email", s.requireUser(s.changeEmail))

	mux.Handle("GET /api/notes", s.requireUser(s.listNotes))
	mux.Handle("POST /api/notes", s.requireUser(s.createNote))
	mux.Handle("GET /api/notes/{id}", s.requireUser(s.getNote))
	mux.Handle("DELETE /api/notes/{id}", s.requireUser(s.deleteNote))
	mux.Handle("GET /api/notes/{id}/collaborators", s.requireUser(s.listCollaborators))
	mux.Handle("POST /api/notes/{id}/collaborators", s.requireUser(s.addCollaborator))
	mux.Handle("PATCH /api/notes/{id}/collaborators/{userID}", s.requireUser(s.updateCollaborator))
	mux.Handle("DELETE /api/notes/{id}/collaborators/{userID}", s.requireUser(s.removeCollaborator))
	mux.Handle("GET /api/notes/{id}/ws", s.requireUser(s.collabSocket))

	mux.Handle("GET /api/admin/users", s.requirePermission(rbac.ManageUsers, s.adminListUsers))
	mux.Handle("PATCH /api/admin/users/{userID}", s.requirePermission(rbac.ManageUsers, s.adminUpdateUser))
	mux.Handle("DELETE /api/admin/users/{userID}", s.requirePermission(rbac.ManageUsers, s.adminDeleteUser))
	mux.Handle("GET /api/admin/notes", s.requirePermission(rbac.ManageUsers, s.adminListNotes))

	mux.Handle("/", staticHandler(s.Static))
	return s.middleware(mux)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.Health.Ping(r.Context()); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": s.Options.Version, "openNotes": s.Live.ActiveHubs()})
}

// background runs fn without delaying the response (for example sending
// email), so SMTP latency and failures don't affect the request. It keeps
// the request's log attributes (request_id); failures are logged as errors.
func (s *Server) background(r *http.Request, what string, fn func(ctx context.Context) error) {
	parent := context.WithoutCancel(r.Context())
	go func() {
		ctx, cancel := context.WithTimeout(parent, 30*time.Second)
		defer cancel()
		if err := fn(ctx); err != nil {
			s.Log.ErrorContext(ctx, what+" failed", "err", err)
		}
	}()
}
