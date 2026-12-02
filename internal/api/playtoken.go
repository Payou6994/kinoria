package api

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Jetons de lecture : le lecteur natif de l'application iOS (VLC) ne sait pas joindre le cookie de session à ses
// requêtes. La page lui demande un jeton pour une adresse de flux précise ; ajouté à l'adresse (?t=), il vaut session
// pour cette seule adresse, pour ce compte et pendant quelques heures.

const playTokenTTL = 12 * time.Hour

type playToken struct {
	uid  int64
	path string
	exp  time.Time
}

type playTokens struct {
	mu sync.Mutex
	m  map[string]playToken
}

func (p *playTokens) issue(uid int64, path string) string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	tok := hex.EncodeToString(b)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		p.m = map[string]playToken{}
	}
	now := time.Now()
	for k, v := range p.m { // jetons expirés : supprimés au passage
		if now.After(v.exp) {
			delete(p.m, k)
		}
	}
	p.m[tok] = playToken{uid: uid, path: path, exp: now.Add(playTokenTTL)}
	return tok
}

// revoke retire les jetons d'un compte (déconnexion, changement de mot de passe, compte modifié par l'administrateur).
func (p *playTokens) revoke(uid int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, v := range p.m {
		if v.uid == uid {
			delete(p.m, k)
		}
	}
}

// check renvoie le compte du jeton s'il est valable pour cette adresse.
func (p *playTokens) check(tok, path string) (int64, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	v, ok := p.m[tok]
	if !ok || time.Now().After(v.exp) || v.path != path {
		return 0, false
	}
	return v.uid, true
}

// streamPath indique si path est une adresse de flux qu'un jeton peut ouvrir (film, épisode, chaîne).
func streamPath(path string) bool {
	return strings.HasPrefix(path, "/api/titles/") && strings.HasSuffix(path, "/stream") ||
		strings.HasPrefix(path, "/api/live/") && strings.HasSuffix(path, "/stream")
}

// playTokenHandler : GET /api/play-token?path=/api/titles/{id}/stream — jeton de lecture pour cette adresse.
func (s *Server) playTokenHandler(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if !streamPath(path) {
		http.Error(w, "adresse de flux attendue", http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]string{"token": s.tokens.issue(userID(r), path)})
}
