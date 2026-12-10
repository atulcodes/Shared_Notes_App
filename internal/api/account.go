package api

import (
	"context"
	"net/http"
	"strings"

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

// register creates an inactive account and emails its activation link. It
// doesn't sign in: the account can't be used until the link is opened.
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
	s.background(r, "activation email", func(ctx context.Context) error { return s.Verifier.SendActivation(ctx, u) })
	writeJSON(w, http.StatusCreated, map[string]string{
		"username": u.Username,
		"message":  "Almost done! We sent an activation link to " + maskEmail(u.Email) + ". Open it to activate your account, then sign in.",
	})
}

// usernameAvailability answers the registration form as the user types:
// is this username valid and free, and if not, what is? Always 200 with a
// friendly message, so the form needs no error handling for these cases.
func (s *Server) usernameAvailability(w http.ResponseWriter, r *http.Request) {
	res, err := s.Usernames.Check(r.Context(), r.URL.Query().Get("username"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store") // the answer changes when someone registers
	writeJSON(w, http.StatusOK, res)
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

// resendActivation sends a new activation link. It needs the username and
// password, so strangers can't use it to probe accounts or flood inboxes.
func (s *Server) resendActivation(w http.ResponseWriter, r *http.Request) {
	var body struct{ Username, Password string }
	if !decode(w, r, &body) {
		return
	}
	u, err := s.Accounts.CheckCredentials(r.Context(), body.Username, body.Password)
	if err == nil {
		err = s.Verifier.SendActivation(r.Context(), u)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{
		"message": "We sent a new activation link to " + maskEmail(u.Email) + ".",
	})
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request, u store.User, status int) {
	if err := s.Sessions.Start(r.Context(), w, u.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	requestInfoFrom(r.Context()).userID = u.ID
	s.Log.InfoContext(r.Context(), "signed in", "user_id", u.ID)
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
	s.background(r, "password reset request", func(ctx context.Context) error { return s.Resets.RequestReset(ctx, email) })
	writeJSON(w, http.StatusAccepted, map[string]string{
		"message": "If an account uses that email, we've sent it a link to reset the password.",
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

// verifyEmail opens an activation or email-change link. It needs no
// session: the link may be opened in another browser.
func (s *Server) verifyEmail(w http.ResponseWriter, r *http.Request) {
	var body struct{ Token string }
	if !decode(w, r, &body) {
		return
	}
	res, err := s.Verifier.Verify(r.Context(), body.Token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	msg := "Your email is now " + res.User.Email + "."
	if res.Activated {
		msg = "Your account @" + res.User.Username + " is activated. Sign in to start writing."
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": msg, "activated": res.Activated})
}

// changeEmail emails a confirmation link to the new address. The current
// email stays in use until that link is opened.
func (s *Server) changeEmail(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct{ Email, Password string }
	if !decode(w, r, &body) {
		return
	}
	email, err := s.Accounts.ChangeEmail(r.Context(), u, body.Email, body.Password)
	if err == nil {
		err = s.Verifier.SendEmailChange(r.Context(), u, email)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{
		"message": "We sent a link to " + email + ". Your email changes when you open it; until then " + u.Email + " stays in use.",
	})
}

// maskEmail hides most of the local part (a•••@example.com): enough for
// the owner to recognise, without echoing the full address.
func maskEmail(e string) string {
	at := strings.LastIndexByte(e, '@')
	if at < 1 {
		return "your email"
	}
	return e[:1] + "•••" + e[at:]
}
