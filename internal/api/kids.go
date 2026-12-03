package api

import (
	"net/http"
	"regexp"
	"strconv"
	"time"
)

// Kids profiles (ticket #22). The profile chosen is kept in the session by the server (selectProfile, ticket #154:
// a header sent by the page was not enforced on media requests and could be dropped); for a kids profile, the
// catalog is limited to its age (viewer), live TV to kids channels, and both the administration and profile
// management are refused. Leaving the kids profile requires the account password.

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

// kidsAge: maximum age of the session's profile (0: adult, or no profile chosen). A profile that can no longer be
// read keeps the request restricted rather than open (kidsUnknown).
func (s *Server) kidsAge(r *http.Request) int {
	u := currentUser(r)
	if u == nil || u.Profile == 0 {
		return 0
	}
	age, err := s.st.ProfileMaxAge(r.Context(), u.ID, u.Profile)
	if err != nil {
		return kidsUnknown
	}
	return age
}

// kidsUnknown: age applied when the session's profile cannot be read (database error): the youngest limit.
const kidsUnknown = 6

// selectProfile: PUT /api/me/profile {id, password} — the profile chosen in this session (0: « Qui regarde ? »).
// Leaving a kids profile, for another profile or for the profile choice, requires the account password.
func (s *Server) selectProfile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID       int64  `json:"id"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	u := currentUser(r)
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		http.Error(w, "connexion requise", http.StatusUnauthorized)
		return
	}
	if in.ID != 0 {
		owner, err := s.st.ProfileOwner(r.Context(), in.ID)
		if err != nil {
			fail(w, err)
			return
		}
		if owner != u.ID {
			http.NotFound(w, r)
			return
		}
	}
	if in.ID != u.Profile && s.kidsAge(r) > 0 && !s.checkPassword(w, r, in.Password) {
		return
	}
	if err := s.st.SetSessionProfile(r.Context(), c.Value, in.ID); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// kidsRefused answers 403 if the request comes from a kids profile (administration, profile management).
func (s *Server) kidsRefused(w http.ResponseWriter, r *http.Request) bool {
	if s.kidsAge(r) == 0 {
		return false
	}
	http.Error(w, "réservé à un profil adulte", http.StatusForbidden)
	return true
}

// verifyPassword: POST /api/me/verify {password} — checks the account password.
func (s *Server) verifyPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if s.checkPassword(w, r, in.Password) {
		w.WriteHeader(http.StatusNoContent)
	}
}

// checkPassword checks the account password (slowed down after failures); false with the answer written otherwise.
func (s *Server) checkPassword(w http.ResponseWriter, r *http.Request, password string) bool {
	u := currentUser(r)
	key := "pwd:" + strconv.FormatInt(u.ID, 10)
	if d := s.limit.blocked(key); d > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(d.Round(time.Second)/time.Second)))
		http.Error(w, "trop d'essais, réessayez dans quelques instants", http.StatusTooManyRequests)
		return false
	}
	if !takeSlot(r) {
		return false
	}
	_, err := s.st.Authenticate(r.Context(), u.Username, password)
	releaseSlot()
	if err != nil {
		s.limit.failed(key)
		http.Error(w, "mot de passe incorrect", http.StatusForbidden)
		return false
	}
	s.limit.reset(key)
	return true
}
