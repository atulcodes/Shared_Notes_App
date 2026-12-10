package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"time"

	"github.com/atulcodes/Shared_Notes_App/internal/apperr"
	"github.com/atulcodes/Shared_Notes_App/internal/logging"
	"github.com/atulcodes/Shared_Notes_App/internal/mail"
	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

var (
	// ErrInvalidVerifyToken: the token is unknown, used, expired, or was
	// replaced by a newer email change request.
	ErrInvalidVerifyToken = apperr.New(apperr.Invalid, "this link is invalid or has expired")
	// ErrEmailVerifiedElsewhere is only ever shown to someone who controls
	// the inbox, so it reveals nothing to a squatter.
	ErrEmailVerifiedElsewhere = apperr.New(apperr.Conflict,
		"another account already uses this email. Use “Forgot password” to recover that account")
	ErrVerifyTooSoon = apperr.New(apperr.TooManyRequests, "we just sent you an email; check your inbox or try again in a minute")
	errAlreadyActive = apperr.New(apperr.Conflict, "your account is already activated; sign in")
)

// VerifyStore is the persistence EmailVerifier needs.
type VerifyStore interface {
	CreateEmailVerification(ctx context.Context, userID int64, email string, tokenHash []byte, expires time.Time) error
	ConsumeEmailVerification(ctx context.Context, tokenHash []byte) (store.Verified, error)
	SetUserType(ctx context.Context, userID int64, t rbac.UserType) (store.User, error)
}

// EmailVerifier proves a user receives mail at an address by sending a
// single-use link. Opening it either activates a new account (its first
// verified email) or completes an email change. Only verified emails are
// trusted: for password reset, uniqueness and admin bootstrap (AdminEmails).
type EmailVerifier struct {
	Store       VerifyStore
	Mail        mail.Sender
	Audit       Auditor
	Log         *slog.Logger
	AdminEmails []string // lower-case; verifying one of these grants admin
	BaseURL     string
	TTL         time.Duration // link lifetime
	Now         func() time.Time
}

func (v *EmailVerifier) now() time.Time {
	if v.Now != nil {
		return v.Now()
	}
	return time.Now()
}

func (v *EmailVerifier) log() *slog.Logger { return logging.Or(v.Log) }

// SendActivation emails a new account the link that activates it.
func (v *EmailVerifier) SendActivation(ctx context.Context, u store.User) error {
	if u.EmailVerified {
		return errAlreadyActive
	}
	return v.send(ctx, u, u.Email, "Activate your Shared Notes account", `Hi %s,

Welcome to Shared Notes! Activate your account "%s" with this link (it expires in %d hours):
%s

Until then you can't sign in. If you didn't sign up, ignore this email.
`)
}

// SendEmailChange emails newEmail a link that makes it u's email. The
// current email stays in use until the link is opened.
func (v *EmailVerifier) SendEmailChange(ctx context.Context, u store.User, newEmail string) error {
	return v.send(ctx, u, newEmail, "Confirm your new email for Shared Notes", `Hi %s,

You asked to use this address for your Shared Notes account "%s".
Confirm it with this link (it expires in %d hours):
%s

If you didn't ask for this, ignore this email: your account won't change.
`)
}

func (v *EmailVerifier) send(ctx context.Context, u store.User, email, subject, body string) error {
	token, err := newToken()
	if err != nil {
		return err
	}
	err = v.Store.CreateEmailVerification(ctx, u.ID, email, hashToken(token), v.now().Add(v.TTL))
	if errors.Is(err, store.ErrTooSoon) {
		v.log().InfoContext(ctx, "verification email throttled", "user_id", u.ID)
		return ErrVerifyTooSoon
	}
	if err != nil {
		return err
	}
	// The token travels in the URL fragment, which browsers never send to
	// servers, so it stays out of access logs and link prefetchers.
	link := v.BaseURL + "/#/verify?token=" + url.QueryEscape(token)
	if err := v.Mail.Send(ctx, mail.Message{
		To:      email,
		Subject: subject,
		Text:    fmt.Sprintf(body, u.Name, u.Username, int(v.TTL.Hours()), link),
	}); err != nil {
		return fmt.Errorf("send verification email: %w", err)
	}
	v.log().InfoContext(ctx, "verification email sent", "user_id", u.ID, "activation", !u.EmailVerified)
	return nil
}

// Verify consumes a token from SendActivation or SendEmailChange.
// Verifying an email listed in AdminEmails makes the account an admin.
func (v *EmailVerifier) Verify(ctx context.Context, token string) (store.Verified, error) {
	if token == "" {
		return store.Verified{}, ErrInvalidVerifyToken
	}
	res, err := v.Store.ConsumeEmailVerification(ctx, hashToken(token))
	switch {
	case errors.Is(err, store.ErrNotFound):
		v.log().InfoContext(ctx, "verification link invalid or expired")
		return store.Verified{}, ErrInvalidVerifyToken
	case errors.Is(err, store.ErrEmailTaken):
		v.log().InfoContext(ctx, "verification refused: email verified by another account")
		return store.Verified{}, ErrEmailVerifiedElsewhere
	case err != nil:
		return store.Verified{}, err
	}
	if res.Activated {
		v.Audit.Record(ctx, res.User, "activate_account")
	} else {
		v.Audit.Record(ctx, res.User, "change_email")
	}
	if slices.Contains(v.AdminEmails, res.User.Email) && res.User.Type != rbac.Admin {
		if res.User, err = v.Store.SetUserType(ctx, res.User.ID, rbac.Admin); err != nil {
			return res, err
		}
		v.Audit.Record(ctx, res.User, "promote_admin", "reason", "verified ADMIN_EMAILS address")
	}
	return res, nil
}
