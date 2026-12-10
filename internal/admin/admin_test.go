package admin

import (
	"context"
	"fmt"
	"testing"

	"github.com/atulcodes/Shared_Notes_App/internal/apperr"
	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

var (
	adm = store.User{ID: 1, Username: "adm", Type: rbac.Admin}
	std = store.User{ID: 2, Username: "std", Type: rbac.Std}
)

type fakeStore struct{ types map[int64]rbac.UserType }

func (f *fakeStore) ListUsers(context.Context, string) ([]store.AdminUser, error) { return nil, nil }
func (f *fakeStore) ListAllNotes(context.Context, string) ([]store.AdminNote, error) {
	return nil, nil
}
func (f *fakeStore) SetUserType(_ context.Context, id int64, t rbac.UserType) (store.User, error) {
	if _, ok := f.types[id]; !ok {
		return store.User{}, store.ErrNotFound
	}
	f.types[id] = t
	return store.User{ID: id, Type: t}, nil
}
func (f *fakeStore) DeleteUser(_ context.Context, id int64) ([]string, error) {
	if _, ok := f.types[id]; !ok {
		return nil, store.ErrNotFound
	}
	delete(f.types, id)
	return []string{"owned-note"}, nil
}

// The user has an access row for "shared" but not for "foreign".
func (f *fakeStore) HasAccess(_ context.Context, noteID string, _ int64) (bool, error) {
	return noteID == "shared", nil
}

type fakeLive struct{ log []string }

func (f *fakeLive) NotesWithUser(int64) []string { return []string{"shared", "foreign"} }
func (f *fakeLive) Kick(n string, u int64, _ string) {
	f.log = append(f.log, fmt.Sprintf("kick %s/%d", n, u))
}
func (f *fakeLive) DisconnectUser(u int64, _ string) {
	f.log = append(f.log, fmt.Sprintf("disconnect %d", u))
}

type nopAudit struct{}

func (nopAudit) Record(context.Context, store.User, string, ...any) {}

func newService() (*Service, *fakeStore, *fakeLive) {
	st := &fakeStore{types: map[int64]rbac.UserType{1: rbac.Admin, 2: rbac.Std, 3: rbac.Admin}}
	live := &fakeLive{}
	return &Service{Store: st, Live: live, Audit: nopAudit{}}, st, live
}

func kind(err error) apperr.Kind {
	if e, ok := apperr.As(err); ok {
		return e.Kind
	}
	return 0
}

func TestOnlyAdminsMayAdminister(t *testing.T) {
	s, _, _ := newService()
	ctx := context.Background()
	if _, err := s.ListUsers(ctx, std, ""); kind(err) != apperr.Forbidden {
		t.Fatal("std user listed users")
	}
	if _, err := s.SetUserType(ctx, std, 2, rbac.Admin); kind(err) != apperr.Forbidden {
		t.Fatal("std user promoted themselves")
	}
	if err := s.DeleteUser(ctx, std, 1); kind(err) != apperr.Forbidden {
		t.Fatal("std user deleted someone")
	}
}

func TestSetUserTypeGuards(t *testing.T) {
	s, st, _ := newService()
	ctx := context.Background()
	if _, err := s.SetUserType(ctx, adm, 2, "root"); kind(err) != apperr.Invalid {
		t.Error("unknown type accepted")
	}
	if _, err := s.SetUserType(ctx, adm, adm.ID, rbac.Premium); kind(err) != apperr.Invalid {
		t.Error("admin demoted themselves")
	}
	if _, err := s.SetUserType(ctx, adm, 99, rbac.Premium); kind(err) != apperr.NotFound {
		t.Error("missing user")
	}
	if _, err := s.SetUserType(ctx, adm, 2, rbac.Premium); err != nil || st.types[2] != rbac.Premium {
		t.Errorf("promote to premium: %v", err)
	}
}

func TestDemotionDisconnectsOnlyFromForeignNotes(t *testing.T) {
	s, _, live := newService()
	if _, err := s.SetUserType(context.Background(), adm, 3, rbac.Std); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(live.log) != "[kick foreign/3]" {
		t.Fatalf("got %v", live.log)
	}
}

func TestDeleteUser(t *testing.T) {
	s, st, live := newService()
	ctx := context.Background()
	if err := s.DeleteUser(ctx, adm, adm.ID); kind(err) != apperr.Invalid {
		t.Fatal("admin deleted themselves")
	}
	if err := s.DeleteUser(ctx, adm, 2); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.types[2]; ok || fmt.Sprint(live.log) != "[kick owned-note/0 disconnect 2]" {
		t.Fatalf("store %v, live %v", st.types, live.log)
	}
}
