package auth

import (
	"context"
	"errors"
	"strings"

	"github.com/atulcodes/Shared_Notes_App/internal/apperr"
	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

// ErrInvalidCredentials is returned for a wrong username or password (deliberately indistinguishable).
var ErrInvalidCredentials = apperr.New(apperr.Unauthorized, "invalid username or password")

var (
	errUsernameTaken = apperr.New(apperr.Conflict, "that username is taken")
	errWrongPassword = apperr.New(apperr.Invalid, "your current password is incorrect")
)

// AccountStore is the persistence Accounts needs.
type AccountStore interface {
	CreateUser(ctx context.Context, n store.NewUser) (store.User, error)
	UserByUsername(ctx context.Context, username string) (store.User, string, error)
	SetEmail(ctx context.Context, userID int64, email string) (store.User, error)
}

// Registration is the input to Register.
type Registration struct {
	Username, Email, Name, Password string
}

// Accounts registers users, checks their credentials and changes account
// details. Emails start unverified (see EmailVerifier), so registering
// never fails, or grants anything, because of the email someone typed.
type Accounts struct {
	Store AccountStore
}

// Register validates and creates an account. Name defaults to the username.
func (a *Accounts) Register(ctx context.Context, in Registration) (store.User, error) {
	n := store.NewUser{
		Username: NormalizeUsername(in.Username),
		Email:    NormalizeEmail(in.Email),
		Name:     strings.TrimSpace(in.Name),
		Type:     rbac.Default,
	}
	if n.Name == "" {
		n.Name = n.Username
	}
	if err := firstError(
		ValidateUsername(n.Username), ValidateEmail(n.Email), ValidateName(n.Name), ValidatePassword(in.Password),
	); err != nil {
		return store.User{}, err
	}
	var err error
	if n.PasswordHash, err = HashPassword(in.Password); err != nil {
		return store.User{}, err
	}
	u, err := a.Store.CreateUser(ctx, n)
	if errors.Is(err, store.ErrUsernameTaken) {
		return u, errUsernameTaken
	}
	return u, err
}

// ChangeEmail sets a new (unverified) email after re-checking the user's
// password, so a hijacked session can't redirect account recovery.
func (a *Accounts) ChangeEmail(ctx context.Context, u store.User, email, password string) (store.User, error) {
	email = NormalizeEmail(email)
	if err := ValidateEmail(email); err != nil {
		return store.User{}, err
	}
	_, hash, err := a.Store.UserByUsername(ctx, u.Username)
	if err != nil {
		return store.User{}, err
	}
	if !checkPassword(hash, password) {
		return store.User{}, errWrongPassword
	}
	return a.Store.SetEmail(ctx, u.ID, email)
}

// Authenticate checks a username and password.
func (a *Accounts) Authenticate(ctx context.Context, username, password string) (store.User, error) {
	u, hash, err := a.Store.UserByUsername(ctx, NormalizeUsername(username))
	if errors.Is(err, store.ErrNotFound) {
		checkPassword(string(dummyHash), password) // equalise timing
		return store.User{}, ErrInvalidCredentials
	}
	if err != nil {
		return store.User{}, err
	}
	if !checkPassword(hash, password) {
		return store.User{}, ErrInvalidCredentials
	}
	return u, nil
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
