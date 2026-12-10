// Package notes holds the rules for notes and sharing: who may open,
// share, unshare and delete a note, plus the side effects (disconnecting
// people from live editing and auditing). It knows nothing about HTTP.
package notes

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/atulcodes/Shared_Notes_App/internal/apperr"
	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

var (
	ErrNotFound = apperr.New(apperr.NotFound, "note not found")
	errNoUser   = apperr.New(apperr.NotFound, "no user with that username")
	errShared   = apperr.New(apperr.Conflict, "already shared with this user")
	errNotPeer  = apperr.New(apperr.NotFound, "that person is not an editor of this note")
	errOwnNote  = apperr.New(apperr.Invalid, "you already own this note")
	errNoName   = apperr.New(apperr.Invalid, "enter a username")
)

// Store is the persistence the service needs.
type Store interface {
	CreateNote(ctx context.Context, id string, ownerID int64) error
	ListNotes(ctx context.Context, userID int64) ([]store.NoteSummary, error)
	NoteForUser(ctx context.Context, noteID string, u store.User) (store.NoteMeta, error)
	DeleteNote(ctx context.Context, noteID string) error
	Collaborators(ctx context.Context, noteID string) ([]store.Collaborator, error)
	AddCollaborator(ctx context.Context, noteID, username string) (store.Collaborator, error)
	RemoveCollaborator(ctx context.Context, noteID string, userID int64) error
	UserType(ctx context.Context, userID int64) (rbac.UserType, error)
}

// Live disconnects people from a note's live editing session.
// userID 0 means everyone.
type Live interface {
	Kick(noteID string, userID int64, reason string)
}

// Auditor records privileged or destructive actions.
type Auditor interface {
	Record(actor store.User, action string, kv ...any)
}

type Service struct {
	Store Store
	Live  Live
	Audit Auditor
	NewID func() string // defaults to a random UUIDv4
}

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// CanManage reports whether u may share, unshare or delete the note: its
// owner, or anyone with rbac.AccessAllNotes.
func CanManage(m store.NoteMeta, u store.User) bool {
	return m.Role == "owner" || u.Can(rbac.AccessAllNotes)
}

func (s *Service) Create(ctx context.Context, u store.User) (string, error) {
	newID := s.NewID
	if newID == nil {
		newID = newUUID
	}
	id := newID()
	return id, s.Store.CreateNote(ctx, id, u.ID)
}

func (s *Service) List(ctx context.Context, u store.User) ([]store.NoteSummary, error) {
	return s.Store.ListNotes(ctx, u.ID)
}

// Open returns the note if u may access it. Notes that exist but aren't
// accessible are reported as not found, so their existence isn't leaked.
func (s *Service) Open(ctx context.Context, u store.User, noteID string) (store.NoteMeta, error) {
	if !uuidRe.MatchString(noteID) {
		return store.NoteMeta{}, ErrNotFound
	}
	m, err := s.Store.NoteForUser(ctx, noteID, u)
	if errors.Is(err, store.ErrNotFound) {
		return m, ErrNotFound
	}
	return m, err
}

// manageable opens the note and checks u may manage it.
func (s *Service) manageable(ctx context.Context, u store.User, noteID, denied string) (store.NoteMeta, error) {
	m, err := s.Open(ctx, u, noteID)
	if err != nil {
		return m, err
	}
	if !CanManage(m, u) {
		return m, apperr.New(apperr.Forbidden, denied)
	}
	return m, nil
}

func (s *Service) Delete(ctx context.Context, u store.User, noteID string) error {
	m, err := s.manageable(ctx, u, noteID, "only the owner can delete this note")
	if err != nil {
		return err
	}
	s.Audit.Record(u, "delete_note", "note", m.ID, "owner", m.OwnerID)
	if err := s.Store.DeleteNote(ctx, m.ID); err != nil {
		return err
	}
	s.Live.Kick(m.ID, 0, "this note was deleted")
	return nil
}

func (s *Service) Collaborators(ctx context.Context, u store.User, noteID string) ([]store.Collaborator, error) {
	m, err := s.Open(ctx, u, noteID)
	if err != nil {
		return nil, err
	}
	return s.Store.Collaborators(ctx, m.ID)
}

// Share gives the user with this username edit access.
func (s *Service) Share(ctx context.Context, u store.User, noteID, username string) (store.Collaborator, error) {
	m, err := s.manageable(ctx, u, noteID, "only the owner can share this note")
	if err != nil {
		return store.Collaborator{}, err
	}
	username = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(username), "@"))
	if username == "" {
		return store.Collaborator{}, errNoName
	}
	if username == u.Username && m.Role == "owner" {
		return store.Collaborator{}, errOwnNote
	}
	c, err := s.Store.AddCollaborator(ctx, m.ID, username)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return c, errNoUser
	case errors.Is(err, store.ErrAlreadyShared):
		return c, errShared
	case err != nil:
		return c, err
	}
	s.Audit.Record(u, "share_note", "note", m.ID, "with", c.ID)
	return c, nil
}

// Unshare removes an editor. Managers may remove anyone; an editor may
// remove themselves (leave the note).
func (s *Service) Unshare(ctx context.Context, u store.User, noteID string, target int64) error {
	m, err := s.Open(ctx, u, noteID)
	if err != nil {
		return err
	}
	if !CanManage(m, u) && target != u.ID {
		return apperr.New(apperr.Forbidden, "only the owner can remove people")
	}
	if err := s.Store.RemoveCollaborator(ctx, m.ID, target); errors.Is(err, store.ErrNotFound) {
		return errNotPeer
	} else if err != nil {
		return err
	}
	if target != u.ID {
		s.Audit.Record(u, "unshare_note", "note", m.ID, "user", target)
	}
	// Someone who can open every note keeps access, so stays connected.
	if t, err := s.Store.UserType(ctx, target); err == nil && t.Can(rbac.AccessAllNotes) {
		return nil
	}
	s.Live.Kick(m.ID, target, "your access to this note was removed")
	return nil
}

func newUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40 // version 4
	b[8] = b[8]&0x3f | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
