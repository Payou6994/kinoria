package api

import (
	"errors"
	"net/http"
	"strings"

	"kinoria/internal/store"
)

// ownedProfile vérifie que le profil {pid} appartient au compte connecté.
func (s *Server) ownedProfile(w http.ResponseWriter, r *http.Request) (int64, bool) {
	pid, ok := pathID(r, "pid")
	if !ok {
		http.Error(w, "id invalide", http.StatusBadRequest)
		return 0, false
	}
	owner, err := s.st.ProfileOwner(r.Context(), pid)
	if err != nil {
		fail(w, err)
		return 0, false
	}
	if owner != currentUser(r).ID {
		http.NotFound(w, r)
		return 0, false
	}
	return pid, true
}

func (s *Server) profiles(w http.ResponseWriter, r *http.Request) {
	ps, err := s.st.Profiles(r.Context(), currentUser(r).ID)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, ps)
}

func (s *Server) createProfile(w http.ResponseWriter, r *http.Request) {
	if s.kidsRefused(w, r) {
		return
	}
	var in struct {
		Name   string `json:"name"`
		Lang   string `json:"lang"`
		MaxAge int    `json:"maxAge"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	p, err := s.st.CreateProfile(r.Context(), currentUser(r).ID, in.Name, in.Lang, in.MaxAge)
	profileReply(w, p, err, http.StatusCreated)
}

// updateProfile : PUT /api/profiles/{pid} — nom et langue de l'interface du profil.
func (s *Server) updateProfile(w http.ResponseWriter, r *http.Request) {
	pid, ok := s.ownedProfile(w, r)
	if !ok || s.kidsRefused(w, r) {
		return
	}
	var in struct {
		Name   string `json:"name"`
		Lang   string `json:"lang"`
		MaxAge int    `json:"maxAge"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	p, err := s.st.UpdateProfile(r.Context(), pid, in.Name, in.Lang, in.MaxAge)
	profileReply(w, p, err, http.StatusOK)
}

func profileReply(w http.ResponseWriter, p *store.Profile, err error, status int) {
	switch {
	case errors.Is(err, store.ErrInvalid):
		http.Error(w, "nom invalide (1 à 30 caractères), langue ou âge inconnu", http.StatusBadRequest)
	case errors.Is(err, store.ErrConflict):
		http.Error(w, "ce nom de profil est déjà pris", http.StatusConflict)
	case err != nil:
		fail(w, err)
	default:
		w.WriteHeader(status)
		writeJSON(w, p)
	}
}

func (s *Server) deleteProfile(w http.ResponseWriter, r *http.Request) {
	pid, ok := s.ownedProfile(w, r)
	if !ok || s.kidsRefused(w, r) {
		return
	}
	if err := s.st.DeleteProfile(r.Context(), pid); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) myList(w http.ResponseWriter, r *http.Request) {
	pid, ok := s.ownedProfile(w, r)
	if !ok {
		return
	}
	items, err := s.st.MyList(r.Context(), pid)
	s.titlesJSON(w, r, items, err)
}

func (s *Server) myListIDs(w http.ResponseWriter, r *http.Request) {
	pid, ok := s.ownedProfile(w, r)
	if !ok {
		return
	}
	ids, err := s.st.MyListIDs(r.Context(), pid)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, ids)
}

func (s *Server) setInList(in bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pid, ok := s.ownedProfile(w, r)
		if !ok {
			return
		}
		id, ok := pathID(r, "id")
		if !ok {
			http.Error(w, "id invalide", http.StatusBadRequest)
			return
		}
		if err := s.st.SetInList(r.Context(), pid, id, in); err != nil {
			if strings.Contains(err.Error(), "FOREIGN KEY") {
				http.NotFound(w, r)
				return
			}
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
