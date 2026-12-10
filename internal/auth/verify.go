package auth

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"time"

	"github.com/atulcodes/Shared_Notes_App/internal/apperr"
	"github.com/atulcodes/Shared_Notes_App/internal/mail"
	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

var (
	// ErrInvalidVerifyToken: the token is unknown, used, expired, or was sent
	// to an email the account no longer uses.
	ErrInvalidVerifyToken = apperr.New(apperr.Invalid, "this verification link is invalid or has expired")
	// ErrEmailVerifiedElsewhere is only ever shown to someone who controls
	// the inbox, so it reveals nothing to a squatter.
	ErrEmailVerifiedElsewhere = apperr.New(apperr.Conflict,
		"another account has already verified this email. Use “Forgot password” to recover that account, or change the email on this one")
	ErrVerifyTooSoon   = apperr.New(apperr.TooManyRequests, "we just sent a verification email; check your inbox or try again in a minute")
	errAlreadyVerified = apperr.New(apperr.Conflict, "your email is already verified")
)

// VerifyStore is the persistence EmailVerifier needs.
type VerifyStore interface {
	CreateEmailVerification(ctx context.Context, userID int64, email string, tokenHash []byte, expires time.Time) error
	ConsumeEmailVerification(ctx context.Context, tokenHash []byte) (store.User, error)
	SetUserType(ctx context.Context, userID int64, t rbac.UserType) (store.User, error)
}

// EmailVerifier proves a user receives mail at their email, by sending a
// single-use link. Only verified emails are trusted: for password reset,
// for uniqueness, and for admin bootstrap (AdminEmails).
type EmailVerifier struct {
	Store       VerifyStore
	Mail        mail.Sender
	Audit       Auditor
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

// Send emails u a link to verify their current email. It returns
// ErrVerifyTooSoon during the cooldown.
func (v *EmailVerifier) Send(ctx context.Context, u store.User) error {
	if u.EmailVerified {
		return errAlreadyVerified
	}
	token, err := newToken()
	if err != nil {
		return err
	}
	err = v.Store.CreateEmailVerification(ctx, u.ID, u.Email, hashToken(token), v.now().Add(v.TTL))
	if errors.Is(err, store.ErrTooSoon) {
		return ErrVerifyTooSoon
	}
	if err != nil {
		return err
	}
	// The token travels in the URL fragment, which browsers never send to
	// servers, so it stays out of access logs and link prefetchers.
	link := v.BaseURL + "/#/verify?token=" + url.QueryEscape(token)
	return v.Mail.Send(ctx, mail.Message{
		To:      u.Email,
		Subject: "Verify your email for Shared Notes",
		Text: fmt.Sprintf(`Hi %s,

Please confirm that this is your email address for the Shared Notes account "%s".
We only use it to help you recover your account.

Verify it with this link (it expires in %d hours):
%s

If you didn't create this account, ignore this email: the address won't be linked to it.
`, u.Name, u.Username, int(v.TTL.Hours()), link),
	})
}

// Verify marks the email verified using a token from Send. Verifying an
// email listed in AdminEmails makes the account an admin.
func (v *EmailVerifier) Verify(ctx context.Context, token string) (store.User, error) {
	if token == "" {
		return store.User{}, ErrInvalidVerifyToken
	}
	u, err := v.Store.ConsumeEmailVerification(ctx, hashToken(token))
	switch {
	case errors.Is(err, store.ErrNotFound):
		return store.User{}, ErrInvalidVerifyToken
	case errors.Is(err, store.ErrEmailTaken):
		return store.User{}, ErrEmailVerifiedElsewhere
	case err != nil:
		return store.User{}, err
	}
	v.Audit.Record(u, "verify_email")
	if slices.Contains(v.AdminEmails, u.Email) && u.Type != rbac.Admin {
		if u, err = v.Store.SetUserType(ctx, u.ID, rbac.Admin); err != nil {
			return u, err
		}
		v.Audit.Record(u, "promote_admin", "reason", "verified ADMIN_EMAILS address")
	}
	return u, nil
}
