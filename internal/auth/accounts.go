package auth

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/atulcodes/Shared_Notes_App/internal/apperr"
	"github.com/atulcodes/Shared_Notes_App/internal/logging"
	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

// ErrInvalidCredentials is returned for a wrong username or password (deliberately indistinguishable).
var ErrInvalidCredentials = apperr.New(apperr.Unauthorized, "invalid username or password")

// ErrNotActivated: the password is right but the account's email isn't
// verified yet. Only someone who knows the password ever sees it.
var ErrNotActivated = apperr.WithCode(apperr.Forbidden, "not_activated",
	"your account isn't activated yet. Open the link we emailed you, or send a new one")

var (
	errUsernameTaken = apperr.New(apperr.Conflict, "that username is taken")
	errWrongPassword = apperr.New(apperr.Invalid, "your current password is incorrect")
	errSameEmail     = apperr.New(apperr.Invalid, "that's already your email")
)

// AccountStore is the persistence Accounts needs.
type AccountStore interface {
	CreateUser(ctx context.Context, n store.NewUser) (store.User, error)
	UserByUsername(ctx context.Context, username string) (store.User, string, error)
}

// Registration is the input to Register. Username, Email and Password are
// required; Name is optional (the username is shown when it's empty).
type Registration struct {
	Username, Email, Name, Password string
}

// Accounts registers users, checks their credentials and validates
// account changes. A new account is inactive until its email is verified
// (see EmailVerifier), so registering grants nothing by itself.
type Accounts struct {
	Store AccountStore
	Log   *slog.Logger
}

func (a *Accounts) log() *slog.Logger { return logging.Or(a.Log) }

// Register validates and creates an inactive account.
func (a *Accounts) Register(ctx context.Context, in Registration) (store.User, error) {
	n := store.NewUser{
		Username: NormalizeUsername(in.Username),
		Email:    NormalizeEmail(in.Email),
		Name:     strings.TrimSpace(in.Name),
		Type:     rbac.Default,
	}
	if n.Name == n.Username {
		n.Name = "" // not stored: the username is shown instead
	}
	var nameErr error
	if n.Name != "" {
		nameErr = ValidateName(n.Name)
	}
	if err := firstError(
		ValidateUsername(n.Username), ValidateEmail(n.Email), nameErr, ValidatePassword(in.Password),
	); err != nil {
		return store.User{}, err
	}
	var err error
	if n.PasswordHash, err = HashPassword(in.Password); err != nil {
		return store.User{}, err
	}
	u, err := a.Store.CreateUser(ctx, n)
	if errors.Is(err, store.ErrUsernameTaken) {
		a.log().InfoContext(ctx, "registration refused: username taken")
		return u, errUsernameTaken
	}
	if err != nil {
		return u, err
	}
	a.log().InfoContext(ctx, "account registered (pending activation)", "user_id", u.ID)
	return u, nil
}

// Authenticate checks a username and password, and that the account is
// active. The password is checked first, so ErrNotActivated reveals nothing
// to someone who doesn't know it.
func (a *Accounts) Authenticate(ctx context.Context, username, password string) (store.User, error) {
	u, err := a.CheckCredentials(ctx, username, password)
	if err != nil {
		return u, err
	}
	if !u.EmailVerified {
		a.log().InfoContext(ctx, "sign-in refused: account not activated", "user_id", u.ID)
		return store.User{}, ErrNotActivated
	}
	return u, nil
}

// CheckCredentials checks a username and password, whether or not the
// account is active (used to resend an activation link).
func (a *Accounts) CheckCredentials(ctx context.Context, username, password string) (store.User, error) {
	u, hash, err := a.Store.UserByUsername(ctx, NormalizeUsername(username))
	if errors.Is(err, store.ErrNotFound) {
		checkPassword(string(dummyHash), password) // equalise timing
		a.log().InfoContext(ctx, "sign-in failed: unknown username")
		return store.User{}, ErrInvalidCredentials
	}
	if err != nil {
		return store.User{}, err
	}
	if !checkPassword(hash, password) {
		a.log().InfoContext(ctx, "sign-in failed: wrong password", "user_id", u.ID)
		return store.User{}, ErrInvalidCredentials
	}
	return u, nil
}

// ChangeEmail validates a request to change u's email, re-checking the
// password so a hijacked session can't redirect account recovery. It
// returns the normalized new email; the change takes effect only when the
// link sent to it is opened (EmailVerifier), so the current email keeps
// working until then.
func (a *Accounts) ChangeEmail(ctx context.Context, u store.User, email, password string) (string, error) {
	email = NormalizeEmail(email)
	if err := ValidateEmail(email); err != nil {
		return "", err
	}
	if email == u.Email {
		return "", errSameEmail
	}
	_, hash, err := a.Store.UserByUsername(ctx, u.Username)
	if err != nil {
		return "", err
	}
	if !checkPassword(hash, password) {
		a.log().InfoContext(ctx, "email change refused: wrong password")
		return "", errWrongPassword
	}
	return email, nil
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
