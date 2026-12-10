package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/atulcodes/Shared_Notes_App/internal/auth"
	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

// Account endpoints: register, sign in/out, current user, forgot/reset password.

// limitAuth applies the per-IP limit for unauthenticated account endpoints.
func (s *Server) limitAuth(w http.ResponseWriter, r *http.Request) bool {
	if !s.authLimiter.allow(s.clientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "too many attempts, try again in a minute")
		return false
	}
	return true
}

// writeValidation writes a 400 for validation errors and reports whether it did.
func writeValidation(w http.ResponseWriter, err error) bool {
	var ve auth.ValidationError
	if errors.As(err, &ve) {
		writeErr(w, http.StatusBadRequest, ve.Msg)
		return true
	}
	return false
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if !s.limitAuth(w, r) {
		return
	}
	var body struct {
		Username, Email, Name, Password string
	}
	if !decode(w, r, &body) {
		return
	}
	n := store.NewUser{
		Username: auth.NormalizeUsername(body.Username),
		Email:    auth.NormalizeEmail(body.Email),
		Name:     strings.TrimSpace(body.Name),
		Type:     rbac.Default,
	}
	if n.Name == "" {
		n.Name = n.Username
	}
	for _, err := range []error{
		auth.ValidateUsername(n.Username), auth.ValidateEmail(n.Email),
		auth.ValidateName(n.Name), auth.ValidatePassword(body.Password),
	} {
		if writeValidation(w, err) {
			return
		}
	}
	if slices.Contains(s.AdminEmails, n.Email) {
		n.Type = rbac.Admin
	}
	var err error
	if n.PasswordHash, err = auth.HashPassword(body.Password); err != nil {
		s.internal(w, "hash password", err)
		return
	}
	u, err := s.Store.CreateUser(r.Context(), n)
	switch {
	case errors.Is(err, store.ErrUsernameTaken):
		writeErr(w, http.StatusConflict, "that username is taken")
		return
	case errors.Is(err, store.ErrEmailTaken):
		writeErr(w, http.StatusConflict, "an account with this email already exists; use “Forgot password” to recover it")
		return
	case err != nil:
		s.internal(w, "create user", err)
		return
	}
	s.signIn(w, r, u, http.StatusCreated)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !s.limitAuth(w, r) {
		return
	}
	var body struct{ Username, Password string }
	if !decode(w, r, &body) {
		return
	}
	u, err := s.Auth.Authenticate(r.Context(), body.Username, body.Password)
	if errors.Is(err, auth.ErrInvalidCredentials) {
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err != nil {
		s.internal(w, "authenticate", err)
		return
	}
	s.signIn(w, r, u, http.StatusOK)
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request, u store.User, status int) {
	if err := s.Auth.StartSession(r.Context(), w, u.ID); err != nil {
		s.internal(w, "start session", err)
		return
	}
	writeJSON(w, status, meBody(u))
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

// forgotPassword always answers the same way, and does the work after
// responding, so neither the body nor the timing reveals whether the email
// belongs to an account.
func (s *Server) forgotPassword(w http.ResponseWriter, r *http.Request) {
	if !s.limitAuth(w, r) {
		return
	}
	var body struct{ Email string }
	if !decode(w, r, &body) {
		return
	}
	email := auth.NormalizeEmail(body.Email)
	if writeValidation(w, auth.ValidateEmail(email)) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := s.Resetter.RequestReset(ctx, email); err != nil {
			s.Log.Error("password reset request", "err", err)
		}
	}()
	writeJSON(w, http.StatusAccepted, map[string]string{
		"message": "If an account uses that email, we've sent a link to reset its password.",
	})
}

func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request) {
	if !s.limitAuth(w, r) {
		return
	}
	var body struct{ Token, Password string }
	if !decode(w, r, &body) {
		return
	}
	u, err := s.Resetter.Reset(r.Context(), body.Token, body.Password)
	if writeValidation(w, err) {
		return
	}
	if errors.Is(err, auth.ErrInvalidResetToken) {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		s.internal(w, "reset password", err)
		return
	}
	s.audit(u, "reset_password")
	// All sessions were revoked; drop live editing connections too.
	for _, noteID := range s.Collab.NotesWithUser(u.ID) {
		s.Collab.Kick(noteID, u.ID, "your password was changed; please sign in again")
	}
	s.signIn(w, r, u, http.StatusOK)
}
