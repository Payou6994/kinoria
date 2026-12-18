package api

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Playback tokens: the native player of the iOS app (VLC) cannot attach the session cookie to its requests.
// The page requests a token for a specific stream address; appended to the address (?t=), it acts as a session
// for that address only, for that account and for a few hours.

const playTokenTTL = 12 * time.Hour

// maxTokens: playback tokens kept per account (each playback of the iOS app asks for one).
const maxTokens = 50

type playToken struct {
	uid  int64
	pid  int64 // profile of the session that asked for it: a kids profile stays restricted in the native player
	path string
	exp  time.Time
}

type playTokens struct {
	mu sync.Mutex
	m  map[string]playToken
}

func (p *playTokens) issue(uid, pid int64, path string) string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	tok := hex.EncodeToString(b)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		p.m = map[string]playToken{}
	}
	now := time.Now()
	// Expired tokens removed along the way; an account keeps maxTokens at most, the oldest goes first (a looping client
	// grew the map for 12 hours).
	var oldest string
	n := 0
	for k, v := range p.m {
		switch {
		case now.After(v.exp):
			delete(p.m, k)
		case v.uid == uid:
			n++
			if oldest == "" || v.exp.Before(p.m[oldest].exp) {
				oldest = k
			}
		}
	}
	if n >= maxTokens {
		delete(p.m, oldest)
	}
	p.m[tok] = playToken{uid: uid, pid: pid, path: path, exp: now.Add(playTokenTTL)}
	return tok
}

// revoke removes an account's tokens (sign-out, password change, account modified by the administrator).
// revokeAll removes every token (backup restored).
func (p *playTokens) revokeAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.m = nil
}

func (p *playTokens) revoke(uid int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, v := range p.m {
		if v.uid == uid {
			delete(p.m, k)
		}
	}
}

// check returns the token's account and profile if it is valid for this address.
func (p *playTokens) check(tok, path string) (uid, pid int64, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	v, found := p.m[tok]
	if !found || time.Now().After(v.exp) || v.path != path {
		return 0, 0, false
	}
	return v.uid, v.pid, true
}

// streamPath tells whether path is a stream address a token can open (movie, episode, channel).
func streamPath(path string) bool {
	return strings.HasPrefix(path, "/api/titles/") && strings.HasSuffix(path, "/stream") ||
		strings.HasPrefix(path, "/api/patterns/") && strings.HasSuffix(path, "/stream") ||
		strings.HasPrefix(path, "/api/live/") && (strings.HasSuffix(path, "/stream") || strings.HasSuffix(path, "/replay"))
}

// playTokenHandler: GET /api/play-token?path=/api/titles/{id}/stream — playback token for this address.
func (s *Server) playTokenHandler(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if !streamPath(path) {
		http.Error(w, "adresse de flux attendue", http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]string{"token": s.tokens.issue(userID(r), currentUser(r).Profile, path)})
}
