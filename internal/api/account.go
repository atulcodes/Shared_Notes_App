package api

import (
	"context"
	"net/http"
	"time"

	"github.com/atulcodes/Shared_Notes_App/internal/auth"
	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

// meResponse is the signed-in user plus the permissions their type grants,
// so the web client can gate UI by permission rather than by user type.
type meResponse struct {
	store.User
	Permissions []rbac.Permission `json:"permissions"`
}

func meBody(u store.User) meResponse { return meResponse{User: u, Permissions: u.Type.Permissions()} }

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var in auth.Registration
	if !decode(w, r, &in) {
		return
	}
	u, err := s.Accounts.Register(r.Context(), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.signIn(w, r, u, http.StatusCreated)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var body struct{ Username, Password string }
	if !decode(w, r, &body) {
		return
	}
	u, err := s.Accounts.Authenticate(r.Context(), body.Username, body.Password)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.signIn(w, r, u, http.StatusOK)
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request, u store.User, status int) {
	if err := s.Sessions.Start(r.Context(), w, u.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, status, meBody(u))
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if err := s.Sessions.End(r.Context(), w, r); err != nil {
		s.fail(w, r, err)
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
	var body struct{ Email string }
	if !decode(w, r, &body) {
		return
	}
	email := auth.NormalizeEmail(body.Email)
	if err := auth.ValidateEmail(email); err != nil {
		s.fail(w, r, err)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := s.Resets.RequestReset(ctx, email); err != nil {
			s.Log.Error("password reset request", "err", err)
		}
	}()
	writeJSON(w, http.StatusAccepted, map[string]string{
		"message": "If an account uses that email, we've sent a link to reset its password.",
	})
}

func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request) {
	var body struct{ Token, Password string }
	if !decode(w, r, &body) {
		return
	}
	u, err := s.Resets.Reset(r.Context(), body.Token, body.Password)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.signIn(w, r, u, http.StatusOK)
}
