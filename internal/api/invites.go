package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"kinoria/internal/store"
)

// Invitations (phase 4.1) : l'administrateur crée un lien ; la personne invitée l'ouvre sans compte, choisit son
// identifiant et son mot de passe, et se retrouve connectée.

// inviteDays : durées de validité proposées (jours).
var inviteDays = map[int]bool{1: true, 3: true, 7: true, 30: true}

// invites : GET /api/admin/invites — invitations en attente et récentes.
func (s *Server) invites(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.Invites(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, list)
}

// createInvite : POST /api/admin/invites {note, days} — renvoie l'invitation et son jeton (montré une seule fois).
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

// deleteInvite : DELETE /api/admin/invites/{id}.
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

// clientKey identifie l'appareil qui essaie des jetons d'invitation (limite des essais).
func clientKey(r *http.Request) string {
	return "invite:" + clientIP(r)
}

// inviteStatus : GET /api/invite/{token} — public : l'invitation est-elle encore valable ?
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

// redeemInvite : POST /api/invite/{token} {username, password} — public : crée le compte et ouvre la session.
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
	// Jeton vérifié avant le calcul du mot de passe (bcrypt) : un jeton faux ne coûte rien au serveur.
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
