package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"kinoria/internal/store"
)

// leaseGrace : une lecture qui vient de fermer sa dernière requête reste « en cours » ce temps-là pour elle-même.
// Un saut du lecteur natif de la TV ferme sa requête avant d'en ouvrir une autre ; le fournisseur compte encore
// l'ancienne connexion quelques secondes, il ne faut donc pas revérifier le compte entre les deux.
const leaseGrace = 15 * time.Second

// accountLag : le fournisseur compte encore une connexion fermée pendant un moment (son compteur de connexions
// actives se met à jour avec retard). Une lecture que Kinoria a fermée depuis moins longtemps est retirée de ce
// compteur avant de conclure qu'un appareil hors de Kinoria occupe l'abonnement (ticket #120).
const accountLag = 60 * time.Second

// streamLeases compte les lectures en cours pour respecter le nombre de connexions de l'abonnement.
// Une lecture est identifiée par l'utilisateur et le titre (ou l'épisode) : un saut relance une requête pour la même
// lecture, qui ne compte donc pas comme une connexion de plus, même si l'ancienne requête n'est pas encore fermée.
type streamLeases struct {
	mu     sync.Mutex
	m      map[string]int       // clé de lecture → requêtes ouvertes
	who    map[string]holder    // clé de lecture → qui regarde quoi (message quand tout est pris)
	recent map[string]time.Time // clé de lecture → fermeture de sa dernière requête
	sids   map[string]int64     // clé de lecture → source (n° 1, 2…) de la connexion, pour les lectures fermées
}

// holder décrit une lecture en cours : utilisateur et titre ou chaîne.
type holder struct {
	sid   int64 // source dont la lecture occupe une connexion (plusieurs fournisseurs, ticket #28)
	uid   int64
	user  string
	what  string // « le film « Inception » », « la chaîne TF1 »…
	since time.Time
}

func (l *streamLeases) active() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.m)
}

// acquire réserve une lecture ; faux si la limite de sa source (h.sid) est atteinte (max ≤ 0 : pas de limite). h décrit
// la lecture pour les autres spectateurs (gardé tant qu'elle dure).
func (l *streamLeases) acquire(key string, max int, h holder) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m, l.who, l.sids = map[string]int{}, map[string]holder{}, map[string]int64{}
	}
	if l.m[key] == 0 && max > 0 && l.countSource(h.sid) >= max {
		return false
	}
	if l.m[key] == 0 {
		h.since = time.Now()
		l.who[key] = h
		l.sids[key] = h.sid
	}
	l.m[key]++
	return true
}

// countSource compte les lectures en cours chez une source (verrou tenu).
func (l *streamLeases) countSource(sid int64) int {
	n := 0
	for _, h := range l.who {
		if h.sid == sid {
			n++
		}
	}
	return n
}

// userCount compte les lectures en cours ouvertes par un compte.
func (l *streamLeases) userCount(uid int64) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, h := range l.who {
		if h.uid == uid {
			n++
		}
	}
	return n
}

// userLimit vérifie la limite de lectures simultanées propre au compte (droits) ; "" si elle n'est pas atteinte.
func (s *Server) userLimit(r *http.Request, key string) string {
	u := currentUser(r)
	max := u.Effective().MaxStreams
	if u == nil || max <= 0 || s.streams.holds(key) || s.streams.userCount(u.ID) < max {
		return ""
	}
	if max == 1 {
		return "Votre compte est limité à une lecture à la fois : arrêtez celle en cours pour lancer celle-ci."
	}
	return fmt.Sprintf("Votre compte est limité à %d lectures simultanées : arrêtez-en une pour lancer celle-ci.", max)
}

// busyMessage explique un refus : qui occupe les connexions, et quoi. others : connexions prises hors de Kinoria.
func (l *streamLeases) busyMessage(sid int64, max int, detail bool) string {
	l.mu.Lock()
	var hs []holder
	for _, h := range l.who {
		if h.sid == sid {
			hs = append(hs, h)
		}
	}
	l.mu.Unlock()
	sort.Slice(hs, func(i, j int) bool { return hs[i].since.Before(hs[j].since) })
	if len(hs) > 0 && !detail {
		// Seul un administrateur voit qui regarde quoi ; les autres comptes ont un message général.
		if max == 1 {
			return "La connexion de l'abonnement est déjà utilisée par une autre lecture. Réessayez quand elle se libère."
		}
		return "Toutes les connexions de l'abonnement sont utilisées. Réessayez quand l'une d'elles se libère."
	}
	if len(hs) == 0 {
		if max == 1 {
			return "La connexion de l'abonnement est déjà utilisée hors de Kinoria (TV ou autre appareil). Réessayez quand elle se libère."
		}
		return "Les connexions de l'abonnement sont toutes utilisées hors de Kinoria (TV ou autre appareil). Réessayez quand l'une d'elles se libère."
	}
	parts := make([]string, len(hs))
	for i, h := range hs {
		parts[i] = fmt.Sprintf("%s regarde %s depuis %s", h.user, h.what, sinceText(h.since))
	}
	head := "La connexion de l'abonnement est utilisée : "
	if len(hs) > 1 {
		head = "Les connexions de l'abonnement sont utilisées : "
	}
	return head + strings.Join(parts, " ; ") + ". Arrêtez une lecture pour lancer celle-ci."
}

// sinceText : durée lisible (« 3 min », « 1 h 20 »).
func sinceText(t time.Time) string {
	d := time.Since(t).Round(time.Minute)
	switch {
	case d < time.Minute:
		return "moins d'une minute"
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	h, m := int(d.Hours()), int(d.Minutes())%60
	if m == 0 {
		return fmt.Sprintf("%d h", h)
	}
	return fmt.Sprintf("%d h %02d", h, m)
}

// holds indique si une lecture est déjà en cours sous cette clé (saut, épisode suivant), ou vient juste de l'être.
func (l *streamLeases) holds(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.m[key] > 0 || time.Since(l.recent[key]) < leaseGrace
}

func (l *streamLeases) release(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m[key] <= 1 {
		delete(l.m, key)
		delete(l.who, key)
		if l.recent == nil {
			l.recent = map[string]time.Time{}
		}
		for k, at := range l.recent {
			if time.Since(at) > accountLag {
				delete(l.recent, k)
			}
		}
		l.recent[key] = time.Now()
	} else {
		l.m[key]--
	}
}

// lease réserve une lecture chez la source sid pour la requête ; en cas de refus, la réponse est déjà écrite et ok
// vaut faux. label décrit la lecture pour les autres spectateurs (« le film « Inception » »).
func (s *Server) lease(w http.ResponseWriter, r *http.Request, what, label string, sid int64) (release func(), ok bool) {
	release, msg, _ := s.tryLease(r, what, label, sid)
	if release == nil {
		http.Error(w, msg, http.StatusConflict)
		return nil, false
	}
	return release, true
}

// tryLease réserve une lecture chez la source sid ; sinon rend le message du refus et busy (vrai : la source est
// occupée, une autre source peut prendre le relais ; faux : limite propre au compte Kinoria).
func (s *Server) tryLease(r *http.Request, what, label string, sid int64) (release func(), msg string, busy bool) {
	u := currentUser(r)
	uid, name := int64(0), "quelqu'un"
	if u != nil {
		uid, name = u.ID, u.Username
	}
	key := fmt.Sprintf("%d:%d:%s", uid, sid, what)
	if msg := s.userLimit(r, key); msg != "" {
		return nil, msg, false
	}
	if !s.streams.holds(key) {
		// Nouvelle lecture avec une source Xtream : le compte compte toutes les connexions de l'abonnement, y compris
		// celles que Kinoria ne voit pas (TV en direct, autres appareils). On vérifie qu'il en reste une.
		if acc, err := s.app.AccountFor(r.Context(), sid, true); err == nil && acc != nil && acc.MaxConnections > 0 &&
			acc.ActiveCons-s.streams.recentlyClosed(sid) >= acc.MaxConnections {
			return nil, s.streams.busyMessage(sid, acc.MaxConnections, isAdmin(r)), true
		}
	}
	max := s.app.StreamLimitFor(r.Context(), sid)
	if !s.streams.acquire(key, max, holder{sid: sid, uid: uid, user: name, what: label}) {
		return nil, s.streams.busyMessage(sid, max, isAdmin(r)), true
	}
	return func() { s.streams.release(key) }, "", false
}

// recentlyClosed compte les lectures fermées par Kinoria depuis moins de accountLag et pas reprises depuis : le
// fournisseur les compte peut-être encore parmi les connexions actives.
func (l *streamLeases) recentlyClosed(sid int64) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for k, at := range l.recent {
		if l.m[k] == 0 && l.sids[k] == sid && time.Since(at) < accountLag {
			n++
		}
	}
	return n
}

// errLiveRefused : pas de connexion libre pour ouvrir une chaîne (message pour le spectateur).
type errLiveRefused struct{ msg string }

func (e errLiveRefused) Error() string { return e.msg }

// liveWait : en zappant, la chaîne précédente libère sa connexion un instant après la demande de la suivante.
const liveWait = 4 * time.Second

// liveLease réserve la connexion d'une diffusion de chaîne. La clé est celle de la chaîne, pas du spectateur : tous
// ceux qui la regardent partagent la même connexion (voir play.Hub).
func (s *Server) liveLease(r *http.Request, channel int64, label string) (func(), error) {
	key := fmt.Sprintf("0:live:%d", channel)
	name, uid := "quelqu'un", int64(0)
	if u := currentUser(r); u != nil {
		name, uid = u.Username, u.ID
	}
	if msg := s.userLimit(r, key); msg != "" {
		return nil, errLiveRefused{msg}
	}
	// On vérifie qu'il reste une connexion à l'abonnement (TV ou autre appareil hors Kinoria), sans compter les
	// lectures que Kinoria vient de fermer (zapping, autre film) : le fournisseur les compte encore un moment.
	sid, _ := store.DecodeKey(channel)
	if !s.streams.holds(key) {
		if acc, err := s.app.AccountFor(r.Context(), sid, true); err == nil && acc != nil && acc.MaxConnections > 0 &&
			acc.ActiveCons-s.streams.recentlyClosed(sid) >= acc.MaxConnections {
			return nil, errLiveRefused{s.streams.busyMessage(sid, acc.MaxConnections, isAdmin(r))}
		}
	}
	max := s.app.StreamLimitFor(r.Context(), sid)
	deadline := time.Now().Add(liveWait)
	for !s.streams.acquire(key, max, holder{sid: sid, uid: uid, user: name, what: label}) {
		if time.Now().After(deadline) || r.Context().Err() != nil {
			return nil, errLiveRefused{s.streams.busyMessage(sid, max, isAdmin(r))}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return func() { s.streams.release(key) }, nil
}

// isAdmin indique si la requête vient d'un administrateur.
func isAdmin(r *http.Request) bool {
	u := currentUser(r)
	return u != nil && u.IsAdmin
}
