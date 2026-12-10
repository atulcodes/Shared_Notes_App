package auth

import (
	"context"
	"net/http"
	"time"

	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

const CookieName = "notes_session"

// SessionStore persists sessions by token hash.
type SessionStore interface {
	CreateSession(ctx context.Context, tokenHash []byte, userID int64, expires time.Time) error
	UserBySession(ctx context.Context, tokenHash []byte) (store.User, error)
	DeleteSession(ctx context.Context, tokenHash []byte) error
}

// Sessions issues and resolves the HttpOnly session cookie.
type Sessions struct {
	Store         SessionStore
	TTL           time.Duration
	SecureCookies bool
}

// Start creates a session for the user and sets the session cookie.
func (s *Sessions) Start(ctx context.Context, w http.ResponseWriter, userID int64) error {
	token, err := newToken()
	if err != nil {
		return err
	}
	expires := time.Now().Add(s.TTL)
	if err := s.Store.CreateSession(ctx, hashToken(token), userID, expires); err != nil {
		return err
	}
	s.setCookie(w, token, expires, 0)
	return nil
}

// End deletes the request's session and clears the cookie.
func (s *Sessions) End(ctx context.Context, w http.ResponseWriter, r *http.Request) error {
	if c, err := r.Cookie(CookieName); err == nil {
		if err := s.Store.DeleteSession(ctx, hashToken(c.Value)); err != nil {
			return err
		}
	}
	s.setCookie(w, "", time.Time{}, -1)
	return nil
}

// User resolves the request's session cookie (store.ErrNotFound if none or expired).
func (s *Sessions) User(r *http.Request) (store.User, error) {
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return store.User{}, store.ErrNotFound
	}
	return s.Store.UserBySession(r.Context(), hashToken(c.Value))
}

func (s *Sessions) setCookie(w http.ResponseWriter, value string, expires time.Time, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: CookieName, Value: value, Path: "/", Expires: expires, MaxAge: maxAge,
		HttpOnly: true, Secure: s.SecureCookies, SameSite: http.SameSiteLaxMode,
	})
}
