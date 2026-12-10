package notes

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/atulcodes/Shared_Notes_App/internal/apperr"
	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

const noteID = "11111111-2222-4333-8444-555555555555"

var (
	owner  = store.User{ID: 1, Username: "owner", Type: rbac.Std}
	editor = store.User{ID: 2, Username: "editor", Type: rbac.Std}
	admin  = store.User{ID: 3, Username: "admin", Type: rbac.Admin}
	other  = store.User{ID: 4, Username: "other", Type: rbac.Std}
)

// fakeStore models one note owned by `owner` and shared with `editor`.
type fakeStore struct {
	deleted bool
	added   []string
	removed []int64
}

func (f *fakeStore) CreateNote(context.Context, string, int64) error { return nil }
func (f *fakeStore) ListNotes(context.Context, int64) ([]store.NoteSummary, error) {
	return nil, nil
}
func (f *fakeStore) NoteForUser(_ context.Context, id string, u store.User) (store.NoteMeta, error) {
	m := store.NoteMeta{ID: id, OwnerID: owner.ID}
	switch {
	case id != noteID:
		return m, store.ErrNotFound
	case u.ID == owner.ID:
		m.Role = "owner"
	case u.ID == editor.ID:
		m.Role = "editor"
	case u.Can(rbac.AccessAllNotes):
		m.Role = "admin"
	default:
		return m, store.ErrNotFound
	}
	return m, nil
}
func (f *fakeStore) DeleteNote(context.Context, string) error { f.deleted = true; return nil }
func (f *fakeStore) Collaborators(context.Context, string) ([]store.Collaborator, error) {
	return nil, nil
}
func (f *fakeStore) AddCollaborator(_ context.Context, _ string, username string) (store.Collaborator, error) {
	switch username {
	case "editor":
		return store.Collaborator{}, store.ErrAlreadyShared
	case "other", "admin":
		f.added = append(f.added, username)
		return store.Collaborator{ID: 9, Username: username}, nil
	}
	return store.Collaborator{}, store.ErrNotFound
}
func (f *fakeStore) RemoveCollaborator(_ context.Context, _ string, id int64) error {
	if id != editor.ID && id != admin.ID {
		return store.ErrNotFound
	}
	f.removed = append(f.removed, id)
	return nil
}
func (f *fakeStore) UserType(_ context.Context, id int64) (rbac.UserType, error) {
	if id == admin.ID {
		return rbac.Admin, nil
	}
	return rbac.Std, nil
}

type fakeLive struct{ kicks []string }

func (f *fakeLive) Kick(n string, u int64, _ string) {
	f.kicks = append(f.kicks, fmt.Sprintf("%s/%d", n, u))
}

type fakeAudit struct{ actions []string }

func (f *fakeAudit) Record(_ store.User, action string, _ ...any) {
	f.actions = append(f.actions, action)
}

func newService() (*Service, *fakeStore, *fakeLive, *fakeAudit) {
	st, live, au := &fakeStore{}, &fakeLive{}, &fakeAudit{}
	return &Service{Store: st, Live: live, Audit: au, NewID: func() string { return noteID }}, st, live, au
}

func kind(err error) apperr.Kind {
	if e, ok := apperr.As(err); ok {
		return e.Kind
	}
	return 0
}

func TestOpenHidesInaccessibleAndMalformedNotes(t *testing.T) {
	s, _, _, _ := newService()
	ctx := context.Background()
	for _, tc := range []struct {
		u    store.User
		id   string
		want apperr.Kind
	}{
		{owner, noteID, 0}, {editor, noteID, 0}, {admin, noteID, 0},
		{other, noteID, apperr.NotFound}, {owner, "not-a-uuid", apperr.NotFound},
	} {
		if _, err := s.Open(ctx, tc.u, tc.id); kind(err) != tc.want {
			t.Errorf("Open(%s, %s): kind %v, want %v (err %v)", tc.u.Username, tc.id, kind(err), tc.want, err)
		}
	}
}

func TestDeletePermissions(t *testing.T) {
	ctx := context.Background()
	s, st, live, au := newService()
	if err := s.Delete(ctx, editor, noteID); kind(err) != apperr.Forbidden || st.deleted {
		t.Fatalf("editor must not delete: %v", err)
	}
	if err := s.Delete(ctx, admin, noteID); err != nil || !st.deleted {
		t.Fatalf("admin delete: %v", err)
	}
	if fmt.Sprint(live.kicks) != "["+noteID+"/0]" || fmt.Sprint(au.actions) != "[delete_note]" {
		t.Fatalf("kicks %v, audit %v", live.kicks, au.actions)
	}
}

func TestShareRules(t *testing.T) {
	ctx := context.Background()
	s, st, _, au := newService()
	cases := []struct {
		actor    store.User
		username string
		want     apperr.Kind
	}{
		{editor, "other", apperr.Forbidden},
		{owner, "  ", apperr.Invalid},
		{owner, "@Owner", apperr.Invalid}, // own note
		{owner, "editor", apperr.Conflict},
		{owner, "nobody", apperr.NotFound},
		{owner, "@Other", 0},
		{admin, "admin", 0}, // an admin may add themselves to someone's note
	}
	for _, c := range cases {
		if _, err := s.Share(ctx, c.actor, noteID, c.username); kind(err) != c.want {
			t.Errorf("%s shares with %q: kind %v, want %v (%v)", c.actor.Username, c.username, kind(err), c.want, err)
		}
	}
	if fmt.Sprint(st.added) != "[other admin]" || len(au.actions) != 2 {
		t.Fatalf("added %v, audit %v", st.added, au.actions)
	}
}

func TestUnshareRules(t *testing.T) {
	ctx := context.Background()

	s, _, live, au := newService()
	if err := s.Unshare(ctx, editor, noteID, editor.ID); err != nil {
		t.Fatalf("editor may leave: %v", err)
	}
	if len(au.actions) != 0 || len(live.kicks) != 1 {
		t.Fatal("leaving is not audited but does disconnect")
	}

	s, _, _, _ = newService()
	if err := s.Unshare(ctx, editor, noteID, owner.ID); kind(err) != apperr.Forbidden {
		t.Fatalf("editor can't remove others: %v", err)
	}

	s, _, live, au = newService()
	if err := s.Unshare(ctx, owner, noteID, admin.ID); err != nil {
		t.Fatal(err)
	}
	if len(live.kicks) != 0 || fmt.Sprint(au.actions) != "[unshare_note]" {
		t.Fatal("removing an admin keeps them connected (they can open any note) but is audited")
	}

	s, _, _, _ = newService()
	if err := s.Unshare(ctx, owner, noteID, 42); !errors.Is(err, errNotPeer) {
		t.Fatalf("unknown editor: %v", err)
	}
}
