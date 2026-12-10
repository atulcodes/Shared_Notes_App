package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

// meResponse is the signed-in user plus the permissions their type grants,
// so the web client can gate UI by permission rather than by user type.
type meResponse struct {
	store.User
	Permissions []rbac.Permission `json:"permissions"`
}

func meBody(u store.User) meResponse { return meResponse{User: u, Permissions: u.Type.Permissions()} }

// canManage reports whether u may share, unshare or delete the note:
// its owner, or anyone with rbac.AccessAllNotes.
func canManage(m store.NoteMeta, u store.User) bool {
	return m.Role == "owner" || u.Can(rbac.AccessAllNotes)
}

// requirePermission wraps a handler so only users whose type grants p reach it.
func (s *Server) requirePermission(p rbac.Permission, fn func(http.ResponseWriter, *http.Request, store.User)) http.Handler {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if !u.Can(p) {
			writeErr(w, http.StatusForbidden, "you don't have permission to do that")
			return
		}
		fn(w, r, u)
	})
}

// audit records a privileged or destructive action in the structured log.
func (s *Server) audit(actor store.User, action string, kv ...any) {
	args := append([]any{"actor_id", actor.ID, "actor_email", actor.Email, "actor_type", actor.Type, "action", action}, kv...)
	s.Log.Info("audit", args...)
}

// kickUnlessAllAccess disconnects userID from a note it just lost access to,
// unless its user type can open every note anyway.
func (s *Server) kickUnlessAllAccess(ctx context.Context, noteID string, userID int64, reason string) {
	if t, err := s.Store.UserType(ctx, userID); err == nil && t.Can(rbac.AccessAllNotes) {
		return
	}
	s.Collab.Kick(noteID, userID, reason)
}

func (s *Server) adminListUsers(w http.ResponseWriter, r *http.Request, u store.User) {
	users, err := s.Store.ListUsers(r.Context(), strings.TrimSpace(r.URL.Query().Get("q")))
	if err != nil {
		s.internal(w, "list users", err)
		return
	}
	writeJSON(w, http.StatusOK, users)
}

func (s *Server) adminListNotes(w http.ResponseWriter, r *http.Request, u store.User) {
	notes, err := s.Store.ListAllNotes(r.Context(), strings.TrimSpace(r.URL.Query().Get("q")))
	if err != nil {
		s.internal(w, "list all notes", err)
		return
	}
	writeJSON(w, http.StatusOK, notes)
}

func targetUserID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("userID"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "bad user id")
		return 0, false
	}
	return id, true
}

func (s *Server) adminUpdateUser(w http.ResponseWriter, r *http.Request, u store.User) {
	target, ok := targetUserID(w, r)
	if !ok {
		return
	}
	var body struct {
		UserType rbac.UserType `json:"userType"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !body.UserType.Valid() {
		writeErr(w, http.StatusBadRequest, "unknown user type")
		return
	}
	if target == u.ID && !body.UserType.Can(rbac.ManageUsers) {
		writeErr(w, http.StatusBadRequest, "you can't remove your own admin rights")
		return
	}
	updated, err := s.Store.SetUserType(r.Context(), target, body.UserType)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		s.internal(w, "set admin", err)
		return
	}
	s.audit(u, "set_user_type", "user", target, "user_type", body.UserType)
	if !body.UserType.Can(rbac.AccessAllNotes) {
		// Drop live connections to notes they could only open via that permission.
		for _, noteID := range s.Collab.NotesWithUser(target) {
			if has, err := s.Store.HasAccess(r.Context(), noteID, target); err == nil && !has {
				s.Collab.Kick(noteID, target, "your admin access was removed")
			}
		}
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) adminDeleteUser(w http.ResponseWriter, r *http.Request, u store.User) {
	target, ok := targetUserID(w, r)
	if !ok {
		return
	}
	if target == u.ID {
		writeErr(w, http.StatusBadRequest, "you can't delete your own account here")
		return
	}
	connected := s.Collab.NotesWithUser(target)
	deletedNotes, err := s.Store.DeleteUser(r.Context(), target)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		s.internal(w, "delete user", err)
		return
	}
	s.audit(u, "delete_user", "user", target, "deleted_notes", len(deletedNotes))
	for _, noteID := range deletedNotes {
		s.Collab.Kick(noteID, 0, "this note was deleted")
	}
	for _, noteID := range connected {
		s.Collab.Kick(noteID, target, "your account was deleted")
	}
	w.WriteHeader(http.StatusNoContent)
}
