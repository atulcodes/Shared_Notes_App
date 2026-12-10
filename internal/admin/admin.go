// Package admin implements user and note administration (for users with
// rbac.ManageUsers): listing, changing user types and deleting users, with
// guards against admins locking themselves out.
package admin

import (
	"context"
	"errors"
	"strings"

	"github.com/atulcodes/Shared_Notes_App/internal/apperr"
	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

var (
	errNoUser     = apperr.New(apperr.NotFound, "user not found")
	errBadType    = apperr.New(apperr.Invalid, "unknown user type")
	errSelfDemote = apperr.New(apperr.Invalid, "you can't remove your own admin rights")
	errSelfDelete = apperr.New(apperr.Invalid, "you can't delete your own account here")
	errNotAnAdmin = apperr.New(apperr.Forbidden, "you don't have permission to do that")
)

type Store interface {
	ListUsers(ctx context.Context, query string) ([]store.AdminUser, error)
	ListAllNotes(ctx context.Context, query string) ([]store.AdminNote, error)
	SetUserType(ctx context.Context, userID int64, t rbac.UserType) (store.User, error)
	DeleteUser(ctx context.Context, userID int64) ([]string, error)
	HasAccess(ctx context.Context, noteID string, userID int64) (bool, error)
}

// Live manages live editing connections.
type Live interface {
	NotesWithUser(userID int64) []string
	Kick(noteID string, userID int64, reason string)
	DisconnectUser(userID int64, reason string)
}

type Auditor interface {
	Record(ctx context.Context, actor store.User, action string, kv ...any)
}

type Service struct {
	Store Store
	Live  Live
	Audit Auditor
}

// authorize is defence in depth: the HTTP layer already checks this.
func authorize(actor store.User) error {
	if !actor.Can(rbac.ManageUsers) {
		return errNotAnAdmin
	}
	return nil
}

func (s *Service) ListUsers(ctx context.Context, actor store.User, query string) ([]store.AdminUser, error) {
	if err := authorize(actor); err != nil {
		return nil, err
	}
	return s.Store.ListUsers(ctx, strings.TrimSpace(query))
}

func (s *Service) ListNotes(ctx context.Context, actor store.User, query string) ([]store.AdminNote, error) {
	if err := authorize(actor); err != nil {
		return nil, err
	}
	return s.Store.ListAllNotes(ctx, strings.TrimSpace(query))
}

// SetUserType changes a user's type. Losing rbac.AccessAllNotes disconnects
// them from notes they could only open through that permission.
func (s *Service) SetUserType(ctx context.Context, actor store.User, target int64, t rbac.UserType) (store.User, error) {
	if err := authorize(actor); err != nil {
		return store.User{}, err
	}
	if !t.Valid() {
		return store.User{}, errBadType
	}
	if target == actor.ID && !t.Can(rbac.ManageUsers) {
		return store.User{}, errSelfDemote
	}
	u, err := s.Store.SetUserType(ctx, target, t)
	if errors.Is(err, store.ErrNotFound) {
		return u, errNoUser
	}
	if err != nil {
		return u, err
	}
	s.Audit.Record(ctx, actor, "set_user_type", "user", target, "user_type", t)
	if !t.Can(rbac.AccessAllNotes) {
		for _, noteID := range s.Live.NotesWithUser(target) {
			if has, err := s.Store.HasAccess(ctx, noteID, target); err == nil && !has {
				s.Live.Kick(noteID, target, "your admin access was removed")
			}
		}
	}
	return u, nil
}

// DeleteUser deletes the account and every note it owns.
func (s *Service) DeleteUser(ctx context.Context, actor store.User, target int64) error {
	if err := authorize(actor); err != nil {
		return err
	}
	if target == actor.ID {
		return errSelfDelete
	}
	deletedNotes, err := s.Store.DeleteUser(ctx, target)
	if errors.Is(err, store.ErrNotFound) {
		return errNoUser
	}
	if err != nil {
		return err
	}
	s.Audit.Record(ctx, actor, "delete_user", "user", target, "deleted_notes", len(deletedNotes))
	for _, noteID := range deletedNotes {
		s.Live.Kick(noteID, 0, "this note was deleted")
	}
	s.Live.DisconnectUser(target, "your account was deleted")
	return nil
}
