package api

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Kids profiles (ticket #22). The UI tells the current profile (X-Kinoria-Profile header); for a kids profile,
// the catalog is limited to its age (viewer), live TV to kids channels, and both the administration and profile
// management are refused. Leaving the kids profile requires the account password (verifyPassword).

const profileHeader = "X-Kinoria-Profile"

// Channels visible to a kids profile: kids category, or a channel of a kids brand; never a sports or adult
// category ("Disney+ Events" broadcasts sports). Generic words ("enfants") only count for the category:
// "Mariés, deux enfants" is not a kids channel.
var (
	kidsCategory = regexp.MustCompile(`(?i)\b(kids?|enfants?|jeunesse|junior|cartoons?|dessins? anim)`)
	kidsBrand    = regexp.MustCompile(`(?i)\b(kids?|junior|jr|gulli|tiji|piwi|canal ?j|boomerang|cartoon|nick(elodeon)?|disney (channel|junior|jr)|baby ?tv|toons?|teletoon|mattel)\b`)
	notKids      = regexp.MustCompile(`(?i)(\bsports?\b|\badult|\bxxx\b|\+18|18\+)`)
)

// kidsChannel tells whether a channel suits a kids profile.
func kidsChannel(category, name string) bool {
	if notKids.MatchString(category) || notKids.MatchString(name) {
		return false
	}
	return kidsCategory.MatchString(category) || kidsBrand.MatchString(name)
}

// kidsAge: maximum age of the request's current profile (0: adult, or profile missing or from another account).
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

// kidsRefused answers 403 if the request comes from a kids profile (administration, profile management).
func (s *Server) kidsRefused(w http.ResponseWriter, r *http.Request) bool {
	if s.kidsAge(r) == 0 {
		return false
	}
	http.Error(w, "réservé à un profil adulte", http.StatusForbidden)
	return true
}

// verifyPassword: POST /api/me/verify {password} — checks the account password (leaving a kids profile).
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
