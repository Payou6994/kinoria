package api

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// leaseGrace : une lecture qui vient de fermer sa dernière requête reste « en cours » ce temps-là pour elle-même.
// Un saut du lecteur natif de la TV ferme sa requête avant d'en ouvrir une autre ; le fournisseur compte encore
// l'ancienne connexion quelques secondes, il ne faut donc pas revérifier le compte entre les deux.
const leaseGrace = 15 * time.Second

// streamLeases compte les lectures en cours pour respecter le nombre de connexions de l'abonnement.
// Une lecture est identifiée par l'utilisateur et le titre (ou l'épisode) : un saut relance une requête pour la même
// lecture, qui ne compte donc pas comme une connexion de plus, même si l'ancienne requête n'est pas encore fermée.
type streamLeases struct {
	mu     sync.Mutex
	m      map[string]int       // clé de lecture → requêtes ouvertes
	recent map[string]time.Time // clé de lecture → fermeture de sa dernière requête
}

func (l *streamLeases) active() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.m)
}

// acquire réserve une lecture ; faux si la limite est atteinte (max ≤ 0 : pas de limite).
func (l *streamLeases) acquire(key string, max int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[string]int{}
	}
	if l.m[key] == 0 && max > 0 && len(l.m) >= max {
		return false
	}
	l.m[key]++
	return true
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
		if l.recent == nil {
			l.recent = map[string]time.Time{}
		}
		for k, at := range l.recent {
			if time.Since(at) > leaseGrace {
				delete(l.recent, k)
			}
		}
		l.recent[key] = time.Now()
	} else {
		l.m[key]--
	}
}

// lease réserve une lecture pour la requête ; en cas de refus, la réponse est déjà écrite et ok vaut faux.
func (s *Server) lease(w http.ResponseWriter, r *http.Request, what string) (release func(), ok bool) {
	uid := int64(0)
	if u := currentUser(r); u != nil {
		uid = u.ID
	}
	key := fmt.Sprintf("%d:%s", uid, what)
	if !s.streams.holds(key) {
		// Nouvelle lecture avec une source Xtream : le compte compte toutes les connexions de l'abonnement, y compris
		// celles que Kinoria ne voit pas (TV en direct, autres appareils). On vérifie qu'il en reste une.
		if acc, err := s.app.FreshAccount(r.Context()); err == nil && acc != nil && acc.MaxConnections > 0 && acc.ActiveCons >= acc.MaxConnections {
			msg := fmt.Sprintf("Les %d connexions de l'abonnement sont utilisées (TV ou autre appareil). Réessayez quand l'une d'elles se libère.", acc.MaxConnections)
			if acc.MaxConnections == 1 {
				msg = "La connexion de l'abonnement est déjà utilisée (TV ou autre appareil). Réessayez quand elle se libère."
			}
			http.Error(w, msg, http.StatusConflict)
			return nil, false
		}
	}
	max := s.app.StreamLimit(r.Context())
	if !s.streams.acquire(key, max) {
		msg := fmt.Sprintf("Les %d lectures simultanées autorisées sont en cours. Arrêtez-en une pour lancer celle-ci.", max)
		if max == 1 {
			msg = "Une lecture est déjà en cours et l'abonnement n'en autorise qu'une à la fois. Arrêtez-la pour lancer celle-ci."
		}
		http.Error(w, msg, http.StatusConflict)
		return nil, false
	}
	return func() { s.streams.release(key) }, true
}

// recentPrefix indique si une lecture dont la clé commence par prefix s'est terminée il y a moins de leaseGrace
// (le fournisseur la compte peut-être encore).
func (l *streamLeases) recentPrefix(prefix string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, at := range l.recent {
		if strings.HasPrefix(k, prefix) && time.Since(at) < leaseGrace {
			return true
		}
	}
	return false
}

// errLiveRefused : pas de connexion libre pour ouvrir une chaîne (message pour le spectateur).
type errLiveRefused struct{ msg string }

func (e errLiveRefused) Error() string { return e.msg }

// liveWait : en zappant, la chaîne précédente libère sa connexion un instant après la demande de la suivante.
const liveWait = 4 * time.Second

// liveLease réserve la connexion d'une diffusion de chaîne. La clé est celle de la chaîne, pas du spectateur : tous
// ceux qui la regardent partagent la même connexion (voir play.Hub).
func (s *Server) liveLease(r *http.Request, channel int64) (func(), error) {
	key := fmt.Sprintf("0:live:%d", channel)
	// Une chaîne vient d'être quittée (zapping) : le fournisseur la compte encore quelques secondes, son compte n'est
	// pas fiable. Sinon, on vérifie qu'il reste une connexion à l'abonnement (TV ou autre appareil hors Kinoria).
	if !s.streams.holds(key) && !s.streams.recentPrefix("0:live:") {
		if acc, err := s.app.FreshAccount(r.Context()); err == nil && acc != nil && acc.MaxConnections > 0 && acc.ActiveCons >= acc.MaxConnections {
			msg := fmt.Sprintf("Les %d connexions de l'abonnement sont utilisées (TV ou autre appareil). Réessayez quand l'une d'elles se libère.", acc.MaxConnections)
			if acc.MaxConnections == 1 {
				msg = "La connexion de l'abonnement est déjà utilisée (TV ou autre appareil). Réessayez quand elle se libère."
			}
			return nil, errLiveRefused{msg}
		}
	}
	max := s.app.StreamLimit(r.Context())
	deadline := time.Now().Add(liveWait)
	for !s.streams.acquire(key, max) {
		if time.Now().After(deadline) || r.Context().Err() != nil {
			msg := fmt.Sprintf("Les %d lectures simultanées autorisées sont en cours. Arrêtez-en une pour regarder cette chaîne.", max)
			if max == 1 {
				msg = "Une lecture est déjà en cours et l'abonnement n'en autorise qu'une à la fois. Arrêtez-la pour regarder cette chaîne."
			}
			return nil, errLiveRefused{msg}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return func() { s.streams.release(key) }, nil
}
