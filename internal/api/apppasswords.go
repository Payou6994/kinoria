package api

import (
	"net/http"
)

// App passwords of the account's profiles, for third-party players (ticket #230, store/apppasswords.go). A kids
// profile session cannot manage them: it would open an adult profile to a player.

// ownProfile: the profile {pid} of the signed-in account, outside a kids profile session.
func (s *Server) ownProfile(w http.ResponseWriter, r *http.Request) (int64, bool) {
	if s.kidsAge(r) > 0 {
		http.Error(w, "indisponible dans un profil enfant", http.StatusForbidden)
		return 0, false
	}
	pid, ok := pathID(r, "pid")
	if !ok {
		http.NotFound(w, r)
		return 0, false
	}
	owner, err := s.st.ProfileOwner(r.Context(), pid)
	if err != nil {
		fail(w, err)
		return 0, false
	}
	if owner != userID(r) {
		http.NotFound(w, r)
		return 0, false
	}
	return pid, true
}

// appPasswords: GET /api/me/app-passwords — the account's profiles that have an app password.
func (s *Server) appPasswords(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.AppPasswords(r.Context(), userID(r))
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, list)
}

// createAppPassword: POST /api/me/app-passwords/{pid} — new app password of a profile, shown once.
func (s *Server) createAppPassword(w http.ResponseWriter, r *http.Request) {
	pid, ok := s.ownProfile(w, r)
	if !ok {
		return
	}
	pw, err := s.st.CreateAppPassword(r.Context(), userID(r), pid)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]string{"password": pw})
}

// deleteAppPassword: DELETE /api/me/app-passwords/{pid} — revokes a profile's app password.
func (s *Server) deleteAppPassword(w http.ResponseWriter, r *http.Request) {
	pid, ok := s.ownProfile(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteAppPassword(r.Context(), userID(r), pid); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
