// Package notes holds the rules for notes and sharing: who may open,
// share, unshare and delete a note, plus the side effects (disconnecting
// people from live editing and auditing). It knows nothing about HTTP.
package notes

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	"github.com/atulcodes/Shared_Notes_App/internal/apperr"
	"github.com/atulcodes/Shared_Notes_App/internal/logging"
	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

var (
	ErrNotFound = apperr.New(apperr.NotFound, "note not found")
	errNoUser   = apperr.New(apperr.NotFound, "no user with that username")
	errShared   = apperr.New(apperr.Conflict, "already shared with this user")
	errNotPeer  = apperr.New(apperr.NotFound, "that person doesn't have access to this note")
	errBadRole  = apperr.New(apperr.Invalid, `access must be "viewer" (can view) or "editor" (can view and edit)`)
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
	AddCollaborator(ctx context.Context, noteID, username, role string) (store.Collaborator, error)
	SetCollaboratorRole(ctx context.Context, noteID string, userID int64, role string) (store.Collaborator, error)
	RemoveCollaborator(ctx context.Context, noteID string, userID int64) error
	UserType(ctx context.Context, userID int64) (rbac.UserType, error)
}

// Live controls people's connections to a note's live editing session.
type Live interface {
	// Kick disconnects a user (userID 0: everyone).
	Kick(noteID string, userID int64, reason string)
	// SetCanEdit changes whether a connected user may edit, without reconnecting.
	SetCanEdit(noteID string, userID int64, canEdit bool)
}

// Auditor records privileged or destructive actions.
type Auditor interface {
	Record(ctx context.Context, actor store.User, action string, kv ...any)
}

type Service struct {
	Store Store
	Live  Live
	Audit Auditor
	Log   *slog.Logger
	NewID func() string // defaults to a random UUIDv4
}

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// CanManage reports whether u may share, unshare or delete the note: its
// owner, or anyone with rbac.AccessAllNotes.
func CanManage(m store.NoteMeta, u store.User) bool {
	return m.Role == "owner" || u.Can(rbac.AccessAllNotes)
}

// CanEdit reports whether u may change the note: its owner, editors, and
// anyone with rbac.AccessAllNotes. Viewers can only read it.
func CanEdit(m store.NoteMeta, u store.User) bool {
	return m.Role == store.RoleOwner || m.Role == store.RoleEditor || u.Can(rbac.AccessAllNotes)
}

// shareRole validates the access level being granted. Empty means editor,
// for clients that predate view-only sharing.
func shareRole(role string) (string, error) {
	switch role {
	case "", store.RoleEditor:
		return store.RoleEditor, nil
	case store.RoleViewer:
		return store.RoleViewer, nil
	}
	return "", errBadRole
}

func (s *Service) log() *slog.Logger { return logging.Or(s.Log) }

func (s *Service) Create(ctx context.Context, u store.User) (string, error) {
	newID := s.NewID
	if newID == nil {
		newID = newUUID
	}
	id := newID()
	if err := s.Store.CreateNote(ctx, id, u.ID); err != nil {
		return "", err
	}
	s.log().InfoContext(ctx, "note created", "note", id)
	return id, nil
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
		s.log().DebugContext(ctx, "note not found or no access", "note", noteID)
		return m, ErrNotFound
	}
	m.CanEdit = CanEdit(m, u)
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
	s.Audit.Record(ctx, u, "delete_note", "note", m.ID, "owner", m.OwnerID)
	if err := s.Store.DeleteNote(ctx, m.ID); err != nil {
		return err
	}
	s.Live.Kick(m.ID, 0, "this note was deleted")
	s.log().InfoContext(ctx, "note deleted", "note", m.ID)
	return nil
}

func (s *Service) Collaborators(ctx context.Context, u store.User, noteID string) ([]store.Collaborator, error) {
	m, err := s.Open(ctx, u, noteID)
	if err != nil {
		return nil, err
	}
	return s.Store.Collaborators(ctx, m.ID)
}

// Share gives the user with this username access: store.RoleViewer (can
// view) or store.RoleEditor (can view and edit). Sharing is by username
// only; emails are private.
func (s *Service) Share(ctx context.Context, u store.User, noteID, username, role string) (store.Collaborator, error) {
	role, err := shareRole(role)
	if err != nil {
		return store.Collaborator{}, err
	}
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
	c, err := s.Store.AddCollaborator(ctx, m.ID, username, role)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return c, errNoUser
	case errors.Is(err, store.ErrAlreadyShared):
		return c, errShared
	case err != nil:
		return c, err
	}
	s.Audit.Record(ctx, u, "share_note", "note", m.ID, "with", c.ID, "role", role)
	return c, nil
}

// SetRole changes what a collaborator may do. People connected to the note
// switch between viewing and editing immediately.
func (s *Service) SetRole(ctx context.Context, u store.User, noteID string, target int64, role string) (store.Collaborator, error) {
	if role != store.RoleEditor && role != store.RoleViewer {
		return store.Collaborator{}, errBadRole
	}
	m, err := s.manageable(ctx, u, noteID, "only the owner can change access")
	if err != nil {
		return store.Collaborator{}, err
	}
	c, err := s.Store.SetCollaboratorRole(ctx, m.ID, target, role)
	if errors.Is(err, store.ErrNotFound) {
		return c, errNotPeer
	}
	if err != nil {
		return c, err
	}
	s.Audit.Record(ctx, u, "set_note_role", "note", m.ID, "user", target, "role", role)
	// Someone who can open every note can always edit it.
	if t, err := s.Store.UserType(ctx, target); err == nil && t.Can(rbac.AccessAllNotes) {
		return c, nil
	}
	s.Live.SetCanEdit(m.ID, target, role == store.RoleEditor)
	return c, nil
}

// Unshare removes a collaborator. Managers may remove anyone; a
// collaborator may remove themselves (leave the note).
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
		s.Audit.Record(ctx, u, "unshare_note", "note", m.ID, "user", target)
	} else {
		s.log().InfoContext(ctx, "left shared note", "note", m.ID)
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
