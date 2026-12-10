package auth

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/atulcodes/Shared_Notes_App/internal/mail"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

type fakeResetStore struct {
	users    map[string]store.User
	tooSoon  bool
	created  [][]byte
	expires  time.Time
	consumed []byte
	newHash  string
}

func (f *fakeResetStore) UserByVerifiedEmail(_ context.Context, email string) (store.User, error) {
	if u, ok := f.users[email]; ok {
		return u, nil
	}
	return store.User{}, store.ErrNotFound
}

func (f *fakeResetStore) CreatePasswordReset(_ context.Context, _ int64, h []byte, exp time.Time) error {
	if f.tooSoon {
		return store.ErrTooSoon
	}
	f.created = append(f.created, h)
	f.expires = exp
	return nil
}

func (f *fakeResetStore) ConsumePasswordReset(_ context.Context, h []byte, newHash string) (store.User, error) {
	for _, c := range f.created {
		if bytes.Equal(c, h) {
			f.consumed, f.newHash = h, newHash
			return f.users["ada@example.com"], nil
		}
	}
	return store.User{}, store.ErrNotFound
}

type fakeLive struct{ disconnected []int64 }

func (f *fakeLive) DisconnectUser(id int64, _ string) { f.disconnected = append(f.disconnected, id) }

type nopAudit struct{}

func (nopAudit) Record(context.Context, store.User, string, ...any) {}

type fakeSender struct{ sent []mail.Message }

func (f *fakeSender) Send(_ context.Context, m mail.Message) error {
	f.sent = append(f.sent, m)
	return nil
}

func newResetter() (*PasswordResetter, *fakeResetStore, *fakeSender) {
	st := &fakeResetStore{users: map[string]store.User{
		"ada@example.com": {ID: 7, Username: "ada", Email: "ada@example.com", Name: "Ada"},
	}}
	snd := &fakeSender{}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return &PasswordResetter{Store: st, Mail: snd, Live: &fakeLive{}, Audit: nopAudit{},
		BaseURL: "https://notes.test", TTL: 30 * time.Minute, Now: func() time.Time { return now }}, st, snd
}

var tokenRe = regexp.MustCompile(`#/reset\?token=(\S+)`)

func TestResetFlow(t *testing.T) {
	p, st, snd := newResetter()
	if err := p.RequestReset(context.Background(), "  ADA@example.com "); err != nil {
		t.Fatal(err)
	}
	if len(snd.sent) != 1 || snd.sent[0].To != "ada@example.com" {
		t.Fatalf("expected one email to ada, got %+v", snd.sent)
	}
	body := snd.sent[0].Text
	if !strings.Contains(body, "https://notes.test/#/reset?token=") || !strings.Contains(body, "Your username is: ada") {
		t.Fatalf("unexpected body:\n%s", body)
	}
	if want := time.Date(2026, 1, 1, 0, 30, 0, 0, time.UTC); !st.expires.Equal(want) {
		t.Fatalf("expires = %v, want %v", st.expires, want)
	}
	token, _ := url.QueryUnescape(tokenRe.FindStringSubmatch(body)[1])
	if bytes.Equal(st.created[0], []byte(token)) {
		t.Fatal("raw token must not be stored")
	}

	if _, err := p.Reset(context.Background(), token, "short"); err == nil {
		t.Fatal("weak password must be rejected")
	}
	if _, err := p.Reset(context.Background(), "wrong-token", "new-password-1"); !errors.Is(err, ErrInvalidResetToken) {
		t.Fatalf("want ErrInvalidResetToken, got %v", err)
	}
	u, err := p.Reset(context.Background(), token, "new-password-1")
	if err != nil || u.ID != 7 {
		t.Fatalf("reset: %v %+v", err, u)
	}
	if got := p.Live.(*fakeLive).disconnected; len(got) != 1 || got[0] != 7 {
		t.Fatalf("live connections should be closed, got %v", got)
	}
	if bcrypt.CompareHashAndPassword([]byte(st.newHash), []byte("new-password-1")) != nil {
		t.Fatal("stored hash doesn't match the new password")
	}
}

func TestResetUnknownEmailSendsNothing(t *testing.T) {
	p, st, snd := newResetter()
	if err := p.RequestReset(context.Background(), "nobody@example.com"); err != nil {
		t.Fatal(err)
	}
	if len(snd.sent) != 0 || len(st.created) != 0 {
		t.Fatal("nothing should be created or sent for unknown emails")
	}
}

func TestResetCooldownIsSilent(t *testing.T) {
	p, st, snd := newResetter()
	st.tooSoon = true
	if err := p.RequestReset(context.Background(), "ada@example.com"); err != nil {
		t.Fatalf("cooldown must look like success, got %v", err)
	}
	if len(snd.sent) != 0 {
		t.Fatal("no email during cooldown")
	}
}

func TestValidators(t *testing.T) {
	for _, ok := range []string{"ada", "ada.lovelace", "a_1-2", "abc", strings.Repeat("a", 32)} {
		if ValidateUsername(ok) != nil {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"ab", "_ada", "Ada", "ada lovelace", "ada@x", strings.Repeat("a", 33), ""} {
		if ValidateUsername(bad) == nil {
			t.Errorf("%q should be invalid", bad)
		}
	}
	if NormalizeUsername("  Ada ") != "ada" {
		t.Error("normalize")
	}
	if ValidateEmail("ada@example.com") != nil || ValidateEmail("Ada <ada@example.com>") == nil {
		t.Error("email validation")
	}
}
