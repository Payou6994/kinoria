package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Activité en cours (phase 4.3) : chaque lecture (film, épisode, chaîne) est inscrite le temps qu'elle dure, avec
// qui regarde quoi et sur quel appareil. L'administrateur peut l'arrêter : ses requêtes sont coupées et elle ne peut
// pas reprendre tout de suite (le lecteur réessaierait sinon).

// stopHold : durée pendant laquelle une lecture arrêtée par l'administrateur ne peut pas reprendre.
const stopHold = 30 * time.Second

// errStoppedMsg : message rendu au lecteur dont la lecture a été arrêtée.
const errStoppedMsg = "Cette lecture a été arrêtée par l'administrateur du serveur."

type activity struct {
	mu      sync.Mutex
	m       map[string]*playing  // clé de lecture → lecture
	stopped map[string]time.Time // clé de lecture → arrêt par l'administrateur
}

// playing est une lecture en cours ; plusieurs requêtes peuvent la servir (sauts, reprise).
type playing struct {
	ID      string    `json:"id"`
	User    string    `json:"user"`
	What    string    `json:"what"`
	Device  string    `json:"device"`
	Address string    `json:"address"`
	Since   time.Time `json:"since"`

	key  string
	reqs map[int]context.CancelFunc
	next int
}

// begin inscrit une requête de lecture ; faux si cette lecture vient d'être arrêtée par l'administrateur.
func (a *activity) begin(key string, p playing, cancel context.CancelFunc) (int, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if at, ok := a.stopped[key]; ok {
		if time.Since(at) < stopHold {
			return 0, false
		}
		delete(a.stopped, key)
	}
	if a.m == nil {
		a.m = map[string]*playing{}
	}
	cur := a.m[key]
	if cur == nil {
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		p.ID, p.key, p.Since, p.reqs = hex.EncodeToString(b), key, time.Now(), map[int]context.CancelFunc{}
		cur = &p
		a.m[key] = cur
	}
	cur.next++
	cur.reqs[cur.next] = cancel
	return cur.next, true
}

// end retire une requête ; la lecture disparaît avec sa dernière requête.
func (a *activity) end(key string, req int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	cur := a.m[key]
	if cur == nil {
		return
	}
	delete(cur.reqs, req)
	if len(cur.reqs) == 0 {
		delete(a.m, key)
	}
}

// stop coupe toutes les requêtes d'une lecture ; faux si elle est inconnue (déjà finie).
func (a *activity) stop(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, p := range a.m {
		if p.ID != id {
			continue
		}
		for _, cancel := range p.reqs {
			cancel()
		}
		delete(a.m, key)
		if a.stopped == nil {
			a.stopped = map[string]time.Time{}
		}
		a.stopped[key] = time.Now()
		return true
	}
	return false
}

func (a *activity) list() []playing {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]playing, 0, len(a.m))
	for _, p := range a.m {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Since.Before(out[j].Since) })
	return out
}

// track inscrit la requête de lecture dans l'activité et la rend arrêtable. En cas de refus (lecture arrêtée par
// l'administrateur il y a peu), la réponse est écrite et ok vaut faux. done retire la requête.
func (s *Server) track(w http.ResponseWriter, r *http.Request, key, what string) (*http.Request, func(), bool) {
	ctx, cancel := context.WithCancel(r.Context())
	name := "quelqu'un"
	if u := currentUser(r); u != nil {
		name = u.Username
	}
	req, ok := s.activity.begin(key, playing{User: name, What: what, Device: deviceName(r.UserAgent()), Address: clientAddr(r)}, cancel)
	if !ok {
		cancel()
		http.Error(w, errStoppedMsg, http.StatusConflict)
		return nil, nil, false
	}
	return r.WithContext(ctx), func() {
		s.activity.end(key, req)
		cancel()
	}, true
}

// userID : identifiant du compte de la requête (0 sans compte).
func userID(r *http.Request) int64 {
	if u := currentUser(r); u != nil {
		return u.ID
	}
	return 0
}

// activityList : GET /api/admin/activity — lectures en cours.
func (s *Server) activityList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.activity.list())
}

// activityStop : DELETE /api/admin/activity/{id} — arrête une lecture.
func (s *Server) activityStop(w http.ResponseWriter, r *http.Request) {
	if !s.activity.stop(r.PathValue("id")) {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// clientAddr : adresse de l'appareil (celle transmise par le proxy inverse s'il y en a un).
func clientAddr(r *http.Request) string {
	if f := r.Header.Get("X-Forwarded-For"); f != "" {
		return strings.TrimSpace(strings.Split(f, ",")[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// deviceName résume l'appareil d'après le User-Agent (« Kinoria TV », « Chrome · Windows »…).
func deviceName(ua string) string {
	if strings.Contains(ua, "KinoriaTV") {
		return "Kinoria TV"
	}
	if strings.Contains(ua, "ExoPlayer") || strings.Contains(ua, "AndroidXMedia3") {
		return "Kinoria TV (lecteur)"
	}
	browser := ""
	switch {
	case strings.Contains(ua, "Edg/"):
		browser = "Edge"
	case strings.Contains(ua, "OPR/"):
		browser = "Opera"
	case strings.Contains(ua, "Firefox/"):
		browser = "Firefox"
	case strings.Contains(ua, "Chrome/"):
		browser = "Chrome"
	case strings.Contains(ua, "Safari/"):
		browser = "Safari"
	}
	system := ""
	switch {
	case strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPad"):
		system = "iOS"
	case strings.Contains(ua, "Android"):
		system = "Android"
	case strings.Contains(ua, "Windows"):
		system = "Windows"
	case strings.Contains(ua, "Mac OS X"):
		system = "macOS"
	case strings.Contains(ua, "Linux"):
		system = "Linux"
	}
	switch {
	case browser != "" && system != "":
		return browser + " · " + system
	case browser != "":
		return browser
	case system != "":
		return system
	}
	return "Appareil inconnu"
}
