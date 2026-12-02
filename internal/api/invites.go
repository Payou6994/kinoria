package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"kinoria/internal/store"
)

// Invitations (phase 4.1): the administrator creates a link; the invited person opens it without an account,
// picks a username and password, and ends up signed in.

// inviteDays: validity periods offered (days).
var inviteDays = map[int]bool{1: true, 3: true, 7: true, 30: true}

// invites: GET /api/admin/invites — pending and recent invitations.
func (s *Server) invites(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.Invites(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, list)
}

// createInvite: POST /api/admin/invites {note, days} — returns the invitation and its token (shown only once).
func (s *Server) createInvite(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Note string `json:"note"`
		Days int    `json:"days"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if !inviteDays[in.Days] {
		in.Days = 7
	}
	note := strings.TrimSpace(in.Note)
	if len([]rune(note)) > 60 {
		note = string([]rune(note)[:60])
	}
	token, inv, err := s.st.CreateInvite(r.Context(), currentUser(r).ID, note, time.Duration(in.Days)*24*time.Hour)
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, map[string]any{"invite": inv, "token": token})
}

// deleteInvite: DELETE /api/admin/invites/{id}.
func (s *Server) deleteInvite(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		http.Error(w, "id invalide", http.StatusBadRequest)
		return
	}
	if err := s.st.DeleteInvite(r.Context(), id); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// clientKey identifies the device trying invitation tokens (attempt limit).
func clientKey(r *http.Request) string {
	return "invite:" + clientIP(r)
}

// inviteStatus: GET /api/invite/{token} — public: is the invitation still valid?
func (s *Server) inviteStatus(w http.ResponseWriter, r *http.Request) {
	key := clientKey(r)
	if s.limit.blocked(key) > 0 {
		http.Error(w, "trop d'essais, réessayez dans quelques instants", http.StatusTooManyRequests)
		return
	}
	ok, exp, err := s.st.InviteValid(r.Context(), r.PathValue("token"))
	if err != nil {
		fail(w, err)
		return
	}
	if !ok {
		s.limit.failed(key)
		http.Error(w, store.ErrInviteInvalid.Error(), http.StatusGone)
		return
	}
	writeJSON(w, map[string]any{"valid": true, "expiresAt": exp.Unix()})
}

// redeemInvite: POST /api/invite/{token} {username, password} — public: creates the account and opens the session.
func (s *Server) redeemInvite(w http.ResponseWriter, r *http.Request) {
	key := clientKey(r)
	if s.limit.blocked(key) > 0 {
		http.Error(w, "trop d'essais, réessayez dans quelques instants", http.StatusTooManyRequests)
		return
	}
	var in credentials
	if !readJSON(w, r, &in) {
		return
	}
	// Token checked before hashing the password (bcrypt): a wrong token costs the server nothing.
	ok, _, err := s.st.InviteValid(r.Context(), r.PathValue("token"))
	if err != nil {
		fail(w, err)
		return
	}
	if !ok {
		s.limit.failed(key)
		http.Error(w, store.ErrInviteInvalid.Error(), http.StatusGone)
		return
	}
	if !takeSlot(r) {
		return
	}
	defer releaseSlot()
	u, err := s.st.RedeemInvite(r.Context(), r.PathValue("token"), in.Username, in.Password)
	switch {
	case errors.Is(err, store.ErrInviteInvalid):
		s.limit.failed(key)
		http.Error(w, err.Error(), http.StatusGone)
		return
	case errors.Is(err, store.ErrWeakPassword), errors.Is(err, store.ErrBadUsername):
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	case errors.Is(err, store.ErrConflict):
		http.Error(w, "cet identifiant est déjà pris", http.StatusConflict)
		return
	case err != nil:
		fail(w, err)
		return
	}
	if err := s.startSession(w, r, u); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, u)
}
