package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"time"

	"github.com/atulcodes/Shared_Notes_App/internal/apperr"
	"github.com/atulcodes/Shared_Notes_App/internal/logging"
	"github.com/atulcodes/Shared_Notes_App/internal/mail"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

// ErrInvalidResetToken: the token is unknown, already used or expired.
var ErrInvalidResetToken = apperr.New(apperr.Invalid, "this reset link is invalid or has expired")

// ResetStore is the persistence PasswordResetter needs.
type ResetStore interface {
	UserByVerifiedEmail(ctx context.Context, email string) (store.User, error)
	CreatePasswordReset(ctx context.Context, userID int64, tokenHash []byte, expires time.Time) error
	ConsumePasswordReset(ctx context.Context, tokenHash []byte, newPasswordHash string) (store.User, error)
}

// Disconnector closes a user's live editing connections.
type Disconnector interface {
	DisconnectUser(userID int64, reason string)
}

// Auditor records security-relevant actions.
type Auditor interface {
	Record(ctx context.Context, actor store.User, action string, kv ...any)
}

// PasswordResetter implements "forgot password": emailing a single-use,
// short-lived link, and setting a new password from it.
type PasswordResetter struct {
	Store   ResetStore
	Mail    mail.Sender
	Live    Disconnector
	Audit   Auditor
	Log     *slog.Logger
	BaseURL string        // public URL of the app, e.g. https://notes.example.com
	TTL     time.Duration // link lifetime
	Now     func() time.Time
}

func (p *PasswordResetter) log() *slog.Logger { return logging.Or(p.Log) }

func (p *PasswordResetter) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// RequestReset emails a reset link to the account that verified this email.
// Unverified claims are ignored, so typing someone else's address at sign-up
// can't capture their reset emails. It returns nil when there is no such
// account (or one was just sent), so callers respond identically either way
// and don't reveal who is registered.
func (p *PasswordResetter) RequestReset(ctx context.Context, email string) error {
	u, err := p.Store.UserByVerifiedEmail(ctx, NormalizeEmail(email))
	if errors.Is(err, store.ErrNotFound) {
		p.log().InfoContext(ctx, "password reset requested for an email no account has verified")
		return nil
	}
	if err != nil {
		return err
	}
	token, err := newToken()
	if err != nil {
		return err
	}
	err = p.Store.CreatePasswordReset(ctx, u.ID, hashToken(token), p.now().Add(p.TTL))
	if errors.Is(err, store.ErrTooSoon) {
		p.log().InfoContext(ctx, "password reset email throttled", "user_id", u.ID)
		return nil
	}
	if err != nil {
		return err
	}
	// The token travels in the URL fragment, which browsers never send to
	// servers, so it doesn't end up in access logs.
	link := fmt.Sprintf("%s/#/reset?token=%s", p.BaseURL, url.QueryEscape(token))
	err = p.Mail.Send(ctx, mail.Message{
		To:      u.Email,
		Subject: "Reset your Shared Notes password",
		Text: fmt.Sprintf(`Hi %s,

Someone (hopefully you) asked to reset the password for your Shared Notes account.
Your username is: %s

Set a new password with this link. It works once and expires in %d minutes:
%s

If you didn't ask for this, you can ignore this email; your password won't change.
`, u.Name, u.Username, int(p.TTL.Minutes()), link),
	})
	if err != nil {
		return fmt.Errorf("send password reset email: %w", err)
	}
	p.log().InfoContext(ctx, "password reset email sent", "user_id", u.ID)
	return nil
}

// Reset sets a new password using a token from RequestReset. On success the
// user's existing sessions are revoked and their live connections closed.
func (p *PasswordResetter) Reset(ctx context.Context, token, newPassword string) (store.User, error) {
	if err := ValidatePassword(newPassword); err != nil {
		return store.User{}, err
	}
	if token == "" {
		return store.User{}, ErrInvalidResetToken
	}
	hash, err := HashPassword(newPassword)
	if err != nil {
		return store.User{}, err
	}
	u, err := p.Store.ConsumePasswordReset(ctx, hashToken(token), hash)
	if errors.Is(err, store.ErrNotFound) {
		p.log().InfoContext(ctx, "password reset link invalid or expired")
		return store.User{}, ErrInvalidResetToken
	}
	if err != nil {
		return u, err
	}
	p.Audit.Record(ctx, u, "reset_password")
	p.Live.DisconnectUser(u.ID, "your password was changed; please sign in again")
	return u, nil
}
