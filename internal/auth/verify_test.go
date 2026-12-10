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
	kept := f.tokens[:0]
	for _, t := range f.tokens { // links for another email stop working
		if t.userID != id || t.email == email {
			kept = append(kept, t)
		}
	}
	f.tokens = append(kept, fakeToken{h, id, email, exp})
	return nil
}

func (f *fakeVerifyStore) ConsumeEmailVerification(_ context.Context, h []byte) (store.Verified, error) {
	for _, t := range f.tokens {
		if !bytes.Equal(t.hash, h) {
			continue
		}
		u := f.users[t.userID]
		for _, o := range f.users {
			if o.ID != u.ID && o.EmailVerified && o.Email == t.email {
				return store.Verified{}, store.ErrEmailTaken
			}
		}
		res := store.Verified{Activated: !u.EmailVerified}
		u.Email, u.EmailVerified = t.email, true
		kept := f.tokens[:0]
		for _, o := range f.tokens {
			if o.userID != u.ID {
				kept = append(kept, o)
			}
		}
		f.tokens = kept
		res.User = *u
		return res, nil
	}
	return store.Verified{}, store.ErrNotFound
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

func TestActivation(t *testing.T) {
	ctx := context.Background()
	v, st, snd := newVerifier(store.User{ID: 1, Username: "ada", Email: "ada@example.com", Name: "Ada", Type: rbac.Std})
	if err := v.SendActivation(ctx, *st.users[1]); err != nil {
		t.Fatal(err)
	}
	if snd.sent[0].To != "ada@example.com" {
		t.Errorf("sent to %q", snd.sent[0].To)
	}
	tok := sentToken(t, snd)
	if bytes.Contains(st.tokens[0].hash, []byte(tok)) || len(st.tokens[0].hash) != 32 {
		t.Error("store must hold only the SHA-256 of the token")
	}
	res, err := v.Verify(ctx, tok)
	if err != nil || !res.Activated || !res.User.EmailVerified || res.User.Type != rbac.Std {
		t.Fatalf("verify: %+v %v", res, err)
	}
	if _, err := v.Verify(ctx, tok); err != ErrInvalidVerifyToken {
		t.Errorf("reuse: %v", err)
	}
	if _, err := v.Verify(ctx, ""); err != ErrInvalidVerifyToken {
		t.Errorf("empty: %v", err)
	}
	if err := v.SendActivation(ctx, res.User); kindOf(err) != apperr.Conflict {
		t.Errorf("already active: %v", err)
	}
}

func TestVerifyCooldown(t *testing.T) {
	v, st, _ := newVerifier(store.User{ID: 1, Email: "ada@example.com"})
	st.tooSoon = true
	if err := v.SendActivation(context.Background(), *st.users[1]); err != ErrVerifyTooSoon || kindOf(err) != apperr.TooManyRequests {
		t.Errorf("cooldown: %v", err)
	}
}

// Changing email keeps the old one until the new one is confirmed, and
// only the latest change request counts.
func TestEmailChange(t *testing.T) {
	ctx := context.Background()
	v, st, snd := newVerifier(store.User{ID: 1, Email: "old@example.com", EmailVerified: true})
	if err := v.SendEmailChange(ctx, *st.users[1], "first@example.com"); err != nil {
		t.Fatal(err)
	}
	first := sentToken(t, snd)
	if err := v.SendEmailChange(ctx, *st.users[1], "new@example.com"); err != nil {
		t.Fatal(err)
	}
	if to := snd.sent[1].To; to != "new@example.com" || st.users[1].Email != "old@example.com" {
		t.Fatalf("link must go to the new address (%q) and not change the email yet (%q)", to, st.users[1].Email)
	}
	if _, err := v.Verify(ctx, first); err != ErrInvalidVerifyToken {
		t.Errorf("a superseded change link must not work: %v", err)
	}
	res, err := v.Verify(ctx, sentToken(t, snd))
	if err != nil || res.Activated || res.User.Email != "new@example.com" {
		t.Fatalf("change: %+v %v", res, err)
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
	if err := v.SendActivation(ctx, *st.users[1]); err != nil {
		t.Fatal(err)
	}
	squatterLink := sentToken(t, snd) // delivered to Ada's inbox, not Mallory's
	if err := v.SendActivation(ctx, *st.users[2]); err != nil {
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
	if err := v.SendActivation(ctx, *st.users[1]); err != nil {
		t.Fatal(err)
	}
	res, err := v.Verify(ctx, sentToken(t, snd))
	if err != nil || res.User.Type != rbac.Admin {
		t.Errorf("verified ADMIN_EMAILS address should grant admin: %+v %v", res, err)
	}
}
