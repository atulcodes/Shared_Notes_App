package auth

import (
	"bytes"
	"context"
	"net/url"
	"regexp"
	"testing"
	"time"

	"github.com/atulcodes/Shared_Notes_App/internal/apperr"
	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

// fakeVerifyStore mimics the real store: tokens are bound to an email, and
// only one account may verify a given email.
type fakeVerifyStore struct {
	users   map[int64]*store.User
	tokens  []fakeToken
	tooSoon bool
}

type fakeToken struct {
	hash    []byte
	userID  int64
	email   string
	expires time.Time
}

func (f *fakeVerifyStore) CreateEmailVerification(_ context.Context, id int64, email string, h []byte, exp time.Time) error {
	if f.tooSoon {
		return store.ErrTooSoon
	}
	f.tokens = append(f.tokens, fakeToken{h, id, email, exp})
	return nil
}

func (f *fakeVerifyStore) ConsumeEmailVerification(_ context.Context, h []byte) (store.User, error) {
	for i, t := range f.tokens {
		if !bytes.Equal(t.hash, h) {
			continue
		}
		u := f.users[t.userID]
		if u.Email != t.email {
			return store.User{}, store.ErrNotFound
		}
		for _, o := range f.users {
			if o.ID != u.ID && o.EmailVerified && o.Email == u.Email {
				return store.User{}, store.ErrEmailTaken
			}
		}
		u.EmailVerified = true
		f.tokens = append(f.tokens[:i], f.tokens[i+1:]...)
		return *u, nil
	}
	return store.User{}, store.ErrNotFound
}

func (f *fakeVerifyStore) SetUserType(_ context.Context, id int64, t rbac.UserType) (store.User, error) {
	f.users[id].Type = t
	return *f.users[id], nil
}

var verifyRe = regexp.MustCompile(`https://notes\.test/#/verify\?token=(\S+)`)

func newVerifier(users ...store.User) (*EmailVerifier, *fakeVerifyStore, *fakeSender) {
	st := &fakeVerifyStore{users: map[int64]*store.User{}}
	for i := range users {
		st.users[users[i].ID] = &users[i]
	}
	snd := &fakeSender{}
	return &EmailVerifier{Store: st, Mail: snd, Audit: nopAudit{}, AdminEmails: []string{"boss@example.com"},
		BaseURL: "https://notes.test", TTL: 24 * time.Hour}, st, snd
}

func sentToken(t *testing.T, snd *fakeSender) string {
	t.Helper()
	m := verifyRe.FindStringSubmatch(snd.sent[len(snd.sent)-1].Text)
	if m == nil {
		t.Fatalf("no verify link in %q", snd.sent[len(snd.sent)-1].Text)
	}
	tok, _ := url.QueryUnescape(m[1])
	return tok
}

func TestVerifyEmail(t *testing.T) {
	ctx := context.Background()
	v, st, snd := newVerifier(store.User{ID: 1, Username: "ada", Email: "ada@example.com", Name: "Ada", Type: rbac.Std})
	if err := v.Send(ctx, *st.users[1]); err != nil {
		t.Fatal(err)
	}
	if snd.sent[0].To != "ada@example.com" {
		t.Errorf("sent to %q", snd.sent[0].To)
	}
	tok := sentToken(t, snd)
	if bytes.Contains(st.tokens[0].hash, []byte(tok)) || len(st.tokens[0].hash) != 32 {
		t.Error("store must hold only the SHA-256 of the token")
	}
	u, err := v.Verify(ctx, tok)
	if err != nil || !u.EmailVerified || u.Type != rbac.Std {
		t.Fatalf("verify: %+v %v", u, err)
	}
	if _, err := v.Verify(ctx, tok); err != ErrInvalidVerifyToken {
		t.Errorf("reuse: %v", err)
	}
	if _, err := v.Verify(ctx, ""); err != ErrInvalidVerifyToken {
		t.Errorf("empty: %v", err)
	}
	if err := v.Send(ctx, u); kindOf(err) != apperr.Conflict {
		t.Errorf("already verified: %v", err)
	}
}

func TestVerifyCooldown(t *testing.T) {
	v, st, _ := newVerifier(store.User{ID: 1, Email: "ada@example.com"})
	st.tooSoon = true
	if err := v.Send(context.Background(), *st.users[1]); err != ErrVerifyTooSoon || kindOf(err) != apperr.TooManyRequests {
		t.Errorf("cooldown: %v", err)
	}
}

func TestVerifyAfterEmailChangeFails(t *testing.T) {
	ctx := context.Background()
	v, st, snd := newVerifier(store.User{ID: 1, Email: "typo@example.com"})
	if err := v.Send(ctx, *st.users[1]); err != nil {
		t.Fatal(err)
	}
	st.users[1].Email = "ada@example.com"
	if _, err := v.Verify(ctx, sentToken(t, snd)); err != ErrInvalidVerifyToken {
		t.Errorf("link for the old email must not verify the new one: %v", err)
	}
}

// A squatter registered first with the victim's email; the victim verifies
// it, and the squatter (who can't read the inbox) never can.
func TestSquatterCannotClaimVerifiedEmail(t *testing.T) {
	ctx := context.Background()
	v, st, snd := newVerifier(
		store.User{ID: 1, Username: "mallory", Email: "ada@example.com"},
		store.User{ID: 2, Username: "ada", Email: "ada@example.com"},
	)
	if err := v.Send(ctx, *st.users[1]); err != nil {
		t.Fatal(err)
	}
	squatterLink := sentToken(t, snd) // delivered to Ada's inbox, not Mallory's
	if err := v.Send(ctx, *st.users[2]); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Verify(ctx, sentToken(t, snd)); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Verify(ctx, squatterLink); err != ErrEmailVerifiedElsewhere {
		t.Errorf("second account verifying the same email: %v", err)
	}
}

func TestAdminEmailNeedsVerification(t *testing.T) {
	ctx := context.Background()
	v, st, snd := newVerifier(store.User{ID: 1, Email: "boss@example.com", Type: rbac.Std})
	if st.users[1].Type != rbac.Std {
		t.Fatal("unverified admin email must not grant admin")
	}
	if err := v.Send(ctx, *st.users[1]); err != nil {
		t.Fatal(err)
	}
	u, err := v.Verify(ctx, sentToken(t, snd))
	if err != nil || u.Type != rbac.Admin {
		t.Errorf("verified ADMIN_EMAILS address should grant admin: %+v %v", u, err)
	}
}
