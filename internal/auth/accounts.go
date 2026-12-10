package auth

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/atulcodes/Shared_Notes_App/internal/apperr"
	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

// ErrInvalidCredentials is returned for a wrong username or password (deliberately indistinguishable).
var ErrInvalidCredentials = apperr.New(apperr.Unauthorized, "invalid username or password")

var (
	errUsernameTaken = apperr.New(apperr.Conflict, "that username is taken")
	errEmailTaken    = apperr.New(apperr.Conflict, "an account with this email already exists; use “Forgot password” to recover it")
)

// AccountStore is the persistence Accounts needs.
type AccountStore interface {
	CreateUser(ctx context.Context, n store.NewUser) (store.User, error)
	UserByUsername(ctx context.Context, username string) (store.User, string, error)
}

// Registration is the input to Register.
type Registration struct {
	Username, Email, Name, Password string
}

// Accounts registers users and checks their credentials.
type Accounts struct {
	Store       AccountStore
	AdminEmails []string // lower-case; these accounts become admins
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
	if slices.Contains(a.AdminEmails, n.Email) {
		n.Type = rbac.Admin
	}
	var err error
	if n.PasswordHash, err = HashPassword(in.Password); err != nil {
		return store.User{}, err
	}
	u, err := a.Store.CreateUser(ctx, n)
	switch {
	case errors.Is(err, store.ErrUsernameTaken):
		return u, errUsernameTaken
	case errors.Is(err, store.ErrEmailTaken):
		return u, errEmailTaken
	}
	return u, err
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
