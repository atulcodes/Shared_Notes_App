package api

import (
	"net/http"

	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

func (s *Server) adminListUsers(w http.ResponseWriter, r *http.Request, u store.User) {
	users, err := s.Admin.ListUsers(r.Context(), u, r.URL.Query().Get("q"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, users)
}

func (s *Server) adminListNotes(w http.ResponseWriter, r *http.Request, u store.User) {
	list, err := s.Admin.ListNotes(r.Context(), u, r.URL.Query().Get("q"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) adminUpdateUser(w http.ResponseWriter, r *http.Request, u store.User) {
	target, ok := pathUserID(w, r)
	if !ok {
		return
	}
	var body struct {
		UserType rbac.UserType `json:"userType"`
	}
	if !decode(w, r, &body) {
		return
	}
	updated, err := s.Admin.SetUserType(r.Context(), u, target, body.UserType)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) adminDeleteUser(w http.ResponseWriter, r *http.Request, u store.User) {
	target, ok := pathUserID(w, r)
	if !ok {
		return
	}
	if err := s.Admin.DeleteUser(r.Context(), u, target); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
