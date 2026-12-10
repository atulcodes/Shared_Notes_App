package auth

import (
	"context"
	"testing"

	"github.com/atulcodes/Shared_Notes_App/internal/apperr"
	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

type fakeAccountStore struct {
	byName map[string]store.NewUser
}

func (f *fakeAccountStore) CreateUser(_ context.Context, n store.NewUser) (store.User, error) {
	if _, ok := f.byName[n.Username]; ok {
		return store.User{}, store.ErrUsernameTaken
	}
	f.byName[n.Username] = n
	return store.User{ID: int64(len(f.byName)), Username: n.Username, Email: n.Email, Name: n.Name, Type: n.Type}, nil
}

func (f *fakeAccountStore) UserByUsername(_ context.Context, name string) (store.User, string, error) {
	n, ok := f.byName[name]
	if !ok {
		return store.User{}, "", store.ErrNotFound
	}
	return store.User{Username: n.Username}, n.PasswordHash, nil
}

func (f *fakeAccountStore) SetEmail(_ context.Context, id int64, email string) (store.User, error) {
	for name, n := range f.byName {
		if n.Email != email {
			n.Email = email
			f.byName[name] = n
		}
		return store.User{ID: id, Username: name, Email: email}, nil
	}
	return store.User{}, store.ErrNotFound
}

func kindOf(err error) apperr.Kind {
	if e, ok := apperr.As(err); ok {
		return e.Kind
	}
	return 0
}

func TestRegisterAndAuthenticate(t *testing.T) {
	ctx := context.Background()
	a := &Accounts{Store: &fakeAccountStore{byName: map[string]store.NewUser{}}}

	u, err := a.Register(ctx, Registration{Username: " Ada ", Email: "ADA@example.com", Password: "password123"})
	if err != nil {
		t.Fatal(err)
	}
	if u.Username != "ada" || u.Email != "ada@example.com" || u.Name != "ada" || u.Type != rbac.Std || u.EmailVerified {
		t.Fatalf("normalisation/defaults wrong: %+v", u)
	}
	// An unverified email proves nothing, so typing a taken one isn't an error.
	if _, err := a.Register(ctx, Registration{Username: "mallory", Email: "ada@example.com", Password: "password123"}); err != nil {
		t.Errorf("same email, other username: %v", err)
	}
	for _, c := range []struct {
		in   Registration
		want apperr.Kind
	}{
		{Registration{Username: "ada", Email: "x@example.com", Password: "password123"}, apperr.Conflict},
		{Registration{Username: "b", Email: "b@example.com", Password: "password123"}, apperr.Invalid},
		{Registration{Username: "bob", Email: "nope", Password: "password123"}, apperr.Invalid},
		{Registration{Username: "bob", Email: "b@example.com", Password: "short"}, apperr.Invalid},
	} {
		if _, err := a.Register(ctx, c.in); kindOf(err) != c.want {
			t.Errorf("%+v: kind %v, want %v (%v)", c.in, kindOf(err), c.want, err)
		}
	}

	if _, err := a.Authenticate(ctx, "ADA", "password123"); err != nil {
		t.Errorf("case-insensitive login: %v", err)
	}
	for _, bad := range [][2]string{{"ada", "wrong-pass"}, {"ghost", "password123"}} {
		if _, err := a.Authenticate(ctx, bad[0], bad[1]); err != ErrInvalidCredentials {
			t.Errorf("%v: want ErrInvalidCredentials, got %v", bad, err)
		}
	}
}

func TestChangeEmailNeedsPassword(t *testing.T) {
	ctx := context.Background()
	a := &Accounts{Store: &fakeAccountStore{byName: map[string]store.NewUser{}}}
	u, err := a.Register(ctx, Registration{Username: "ada", Email: "ada@example.com", Password: "password123"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ChangeEmail(ctx, u, "new@example.com", "wrong-pass"); kindOf(err) != apperr.Invalid {
		t.Errorf("wrong password: %v", err)
	}
	if _, err := a.ChangeEmail(ctx, u, "not-an-email", "password123"); kindOf(err) != apperr.Invalid {
		t.Errorf("bad email: %v", err)
	}
	got, err := a.ChangeEmail(ctx, u, " NEW@example.com ", "password123")
	if err != nil || got.Email != "new@example.com" {
		t.Errorf("change: %+v %v", got, err)
	}
}
