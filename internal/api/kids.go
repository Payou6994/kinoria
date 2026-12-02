package api

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Profils enfants (ticket #22). L'interface indique le profil en cours (en-tête X-Kinoria-Profile) ; pour un profil
// enfant, le catalogue est limité à son âge (viewer), le direct aux chaînes jeunesse, et l'administration comme la
// gestion des profils sont refusées. Quitter le profil enfant demande le mot de passe du compte (verifyPassword).

const profileHeader = "X-Kinoria-Profile"

// Chaînes visibles d'un profil enfant : catégorie jeunesse, ou chaîne d'une marque jeunesse ; jamais une catégorie
// sport ou adultes (« Disney+ Events » y diffuse du sport). Les mots génériques (« enfants ») ne valent que pour la
// catégorie : « Mariés, deux enfants » n'est pas une chaîne jeunesse.
var (
	kidsCategory = regexp.MustCompile(`(?i)\b(kids?|enfants?|jeunesse|junior|cartoons?|dessins? anim)`)
	kidsBrand    = regexp.MustCompile(`(?i)\b(kids?|junior|jr|gulli|tiji|piwi|canal ?j|boomerang|cartoon|nick(elodeon)?|disney (channel|junior|jr)|baby ?tv|toons?|teletoon|mattel)\b`)
	notKids      = regexp.MustCompile(`(?i)(\bsports?\b|\badult|\bxxx\b|\+18|18\+)`)
)

// kidsChannel indique si une chaîne convient à un profil enfant.
func kidsChannel(category, name string) bool {
	if notKids.MatchString(category) || notKids.MatchString(name) {
		return false
	}
	return kidsCategory.MatchString(category) || kidsBrand.MatchString(name)
}

// kidsAge : âge maximal du profil en cours de la requête (0 : adulte, ou profil absent ou d'un autre compte).
func (s *Server) kidsAge(r *http.Request) int {
	u := currentUser(r)
	h := strings.TrimSpace(r.Header.Get(profileHeader))
	if u == nil || h == "" {
		return 0
	}
	id, err := strconv.ParseInt(h, 10, 64)
	if err != nil {
		return 0
	}
	age, err := s.st.ProfileMaxAge(r.Context(), u.ID, id)
	if err != nil {
		return 0
	}
	return age
}

// kidsRefused répond 403 si la requête vient d'un profil enfant (administration, gestion des profils).
func (s *Server) kidsRefused(w http.ResponseWriter, r *http.Request) bool {
	if s.kidsAge(r) == 0 {
		return false
	}
	http.Error(w, "réservé à un profil adulte", http.StatusForbidden)
	return true
}

// verifyPassword : POST /api/me/verify {password} — vérifie le mot de passe du compte (quitter un profil enfant).
func (s *Server) verifyPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	u := currentUser(r)
	key := "pwd:" + strconv.FormatInt(u.ID, 10)
	if d := s.limit.blocked(key); d > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(d.Round(time.Second)/time.Second)))
		http.Error(w, "trop d'essais, réessayez dans quelques instants", http.StatusTooManyRequests)
		return
	}
	if !takeSlot(r) {
		return
	}
	_, err := s.st.Authenticate(r.Context(), u.Username, in.Password)
	releaseSlot()
	if err != nil {
		s.limit.failed(key)
		http.Error(w, "mot de passe incorrect", http.StatusForbidden)
		return
	}
	s.limit.reset(key)
	w.WriteHeader(http.StatusNoContent)
}
