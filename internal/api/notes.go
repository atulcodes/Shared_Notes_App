package api

import (
	"net/http"

	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

func (s *Server) listNotes(w http.ResponseWriter, r *http.Request, u store.User) {
	list, err := s.Notes.List(r.Context(), u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) createNote(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := s.Notes.Create(r.Context(), u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *Server) getNote(w http.ResponseWriter, r *http.Request, u store.User) {
	m, err := s.Notes.Open(r.Context(), u, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) deleteNote(w http.ResponseWriter, r *http.Request, u store.User) {
	if err := s.Notes.Delete(r.Context(), u, r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listCollaborators(w http.ResponseWriter, r *http.Request, u store.User) {
	cs, err := s.Notes.Collaborators(r.Context(), u, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, cs)
}

func (s *Server) addCollaborator(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct{ Username string }
	if !decode(w, r, &body) {
		return
	}
	c, err := s.Notes.Share(r.Context(), u, r.PathValue("id"), body.Username)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) removeCollaborator(w http.ResponseWriter, r *http.Request, u store.User) {
	target, ok := pathUserID(w, r)
	if !ok {
		return
	}
	if err := s.Notes.Unshare(r.Context(), u, r.PathValue("id"), target); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
