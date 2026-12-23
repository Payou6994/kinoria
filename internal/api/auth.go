package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"kinoria/internal/store"
)

const (
	sessionCookie = "kinoria_session"
	sessionTTL    = 30 * 24 * time.Hour
)

type ctxKey int

const userKey ctxKey = 0

func currentUser(r *http.Request) *store.User {
	u, _ := r.Context().Value(userKey).(*store.User)
	return u
}

// publicAPI lists the routes reachable without a session.
func publicAPI(r *http.Request) bool {
	switch r.URL.Path {
	case "/api/setup", "/api/login", "/api/health", "/api/openapi.yaml":
		return true
	}
	// HLS segments: the iOS video player requests them itself, without always attaching the browser cookies.
	// The session id (128 random bits, given only to the account that opened it, valid for the duration of the
	// playback) acts as authorization; see hlsFile.
	if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/hls/") {
		return true
	}
	// Invitation link: opened by someone who does not have an account yet.
	return strings.HasPrefix(r.URL.Path, "/api/invite/")
}

// withAuth requires a session for /api/* (except public routes) and an administrator for /api/admin/*.
func (s *Server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			http.Error(w, "origine refusée", http.StatusForbidden)
			return
		}
		if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
			u, err := s.st.SessionUser(r.Context(), c.Value)
			if err != nil {
				fail(w, err)
				return
			}
			if u != nil {
				r = r.WithContext(context.WithValue(r.Context(), userKey, u))
			}
		}
		// Native player of the iOS app: playback token instead of the cookie (see playtoken.go).
		if t := r.URL.Query().Get("t"); t != "" && currentUser(r) == nil && r.Method == http.MethodGet {
			if uid, pid, ok := s.tokens.check(t, r.URL.Path); ok {
				if u, err := s.st.User(r.Context(), uid); err == nil && u != nil {
					u.Profile = pid
					r = r.WithContext(context.WithValue(r.Context(), userKey, u))
				}
			}
		}
		if publicAPI(r) {
			next.ServeHTTP(w, r)
			return
		}
		u := currentUser(r)
		if u == nil {
			http.Error(w, "connexion requise", http.StatusUnauthorized)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/admin/") && !u.IsAdmin {
			http.Error(w, "réservé aux administrateurs", http.StatusForbidden)
			return
		}
		// Kids profile: no administration, even on an administrator's account.
		if strings.HasPrefix(r.URL.Path, "/api/admin/") && s.kidsRefused(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// sameOrigin blocks write requests coming from another site (on top of the SameSite=Lax cookie).
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	o := strings.TrimPrefix(strings.TrimPrefix(origin, "https://"), "http://")
	// Behind a reverse proxy, the public host may only appear in X-Forwarded-Host.
	for _, h := range []string{r.Host, r.Header.Get("X-Forwarded-Host")} {
		for _, part := range strings.Split(h, ",") {
			if part = strings.TrimSpace(part); part != "" && strings.EqualFold(part, o) {
				return true
			}
		}
	}
	return false
}

func secureRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u *store.User) error {
	token, exp, err := s.st.CreateSession(r.Context(), u.ID, sessionTTL)
	if err != nil {
		return err
	}
	// Secure as soon as the connection is HTTPS (reverse proxy); over HTTP on the local network, the cookie would not get through.
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- HttpOnly, SameSite=Lax, Secure depending on the connection
		Name: sessionCookie, Value: token, Path: "/", Expires: exp, MaxAge: int(sessionTTL.Seconds()),
		HttpOnly: true, Secure: secureRequest(r), SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// limiter slows down password attempts: 5 failures per username, then an increasing lockout.
type limiter struct {
	mu      sync.Mutex
	fail    map[string]*attempts
	pruneAt int // number of keys at which the map is next cleaned
}

// maxAttemptKeys: keys kept before the oldest and the least used ones are forgotten.
const maxAttemptKeys = 10_000

type attempts struct {
	n     int
	until time.Time
	last  time.Time // last failure: the count is forgotten after failForget without failure
}

// failForget: failures older than this no longer count. Previously, the per-username count
// never went down, so 50 typos over months locked the account for everyone.
const failForget = time.Hour

func (l *limiter) blocked(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.fail[shortKey(key)]
	if a == nil {
		return 0
	}
	return time.Until(a.until)
}

// attempt: a key an attempt counts for, and the number of failures that locks it.
type attempt struct {
	key   string
	limit int
}

// reserve counts an attempt for all these keys before the password is checked, or answers how long to wait when one of
// them is locked (nothing is counted then). Counted afterwards, attempts sent together all went through while the first
// ones were still being checked. A success clears the keys (reset); refund takes back an attempt that was not made.
func (l *limiter) reserve(as ...attempt) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	var wait time.Duration
	for _, a := range as {
		if f := l.fail[shortKey(a.key)]; f != nil {
			wait = max(wait, time.Until(f.until))
		}
	}
	if wait > 0 {
		return wait
	}
	for _, a := range as {
		l.count(shortKey(a.key), a.limit)
	}
	return 0
}

func (l *limiter) refund(as ...attempt) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, a := range as {
		if f := l.fail[shortKey(a.key)]; f != nil && f.n > 0 {
			if f.n--; f.n < a.limit {
				f.until = time.Time{}
			}
		}
	}
}

// shortKey: a key holds what a stranger sent (username): a long one is replaced by its hash.
func shortKey(key string) string {
	if len(key) <= 100 {
		return key
	}
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])
}

// loginSlots: maximum simultaneous password checks.
var loginSlots = make(chan struct{}, 2)

func (l *limiter) failed(key string) { l.failedN(key, 5) }

// failedN counts a failure; beyond limit failures, increasing lockout (30 s more per failure, 15 min at most).
func (l *limiter) failedN(key string, limit int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.count(shortKey(key), limit)
}

// count adds a failure to a key (lock held).
func (l *limiter) count(key string, limit int) {
	if len(l.fail) >= max(l.pruneAt, maxAttemptKeys) {
		// Many names tried: forget the old failures and those that happened once. An account under attack keeps its
		// count: a flood of made-up names used to erase it.
		for k, a := range l.fail {
			if time.Since(a.last) > failForget || a.n <= 1 && time.Now().After(a.until) {
				delete(l.fail, k)
			}
		}
		l.pruneAt = 2 * len(l.fail)
	}
	a := l.fail[key]
	if a == nil || time.Since(a.last) > failForget {
		a = &attempts{}
		l.fail[key] = a
	}
	a.n++
	a.last = time.Now()
	if a.n >= limit {
		a.until = time.Now().Add(time.Duration(min(a.n-limit+1, 30)) * 30 * time.Second)
	}
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fail, shortKey(key))
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) setupStatus(w http.ResponseWriter, r *http.Request) {
	n, err := s.st.UserCount(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]bool{"needed": n == 0})
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if !readJSON(w, r, &in) {
		return
	}
	// Wizard already done: immediate refusal, without a password hash (bcrypt) a stranger could multiply.
	if n, err := s.st.UserCount(r.Context()); err != nil || n > 0 {
		if err != nil {
			fail(w, err)
			return
		}
		http.Error(w, store.ErrAlreadySetup.Error(), http.StatusConflict)
		return
	}
	if !takeSlot(r) {
		return
	}
	defer releaseSlot()
	u, err := s.st.Setup(r.Context(), in.Username, in.Password)
	switch {
	case errors.Is(err, store.ErrAlreadySetup):
		http.Error(w, err.Error(), http.StatusConflict)
		return
	case errors.Is(err, store.ErrWeakPassword), errors.Is(err, store.ErrBadUsername):
		http.Error(w, err.Error(), http.StatusBadRequest)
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

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if !readJSON(w, r, &in) {
		return
	}
	// Lockout per device and username: a stranger cannot lock the administrator's account from elsewhere;
	// a device that tries many usernames is slowed down separately.
	ip, name := clientIP(r), strings.ToLower(strings.TrimSpace(in.Username))
	tries := []attempt{{ip + "|" + name, 5}, {"ip:" + ip, 20},
		{"user:" + name, 50}} // per username, all addresses combined: attempts coming from many addresses are slowed down too
	if d := s.limit.reserve(tries...); d > 0 {
		tooManyAttempts(w, d)
		return
	}
	// Password checks (bcrypt, expensive) limited in parallel: a flood of attempts does not saturate the NAS.
	if !takeSlot(r) {
		s.limit.refund(tries...)
		return
	}
	defer releaseSlot()
	u, err := s.st.Authenticate(r.Context(), in.Username, in.Password)
	if errors.Is(err, store.ErrBadCredential) {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	for _, a := range tries {
		s.limit.reset(a.key)
	}
	if err := s.startSession(w, r, u); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, u)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		_ = s.st.DeleteSession(r.Context(), c.Value)
	}
	if u := currentUser(r); u != nil {
		s.tokens.revoke(u.ID) // native player playback tokens: they do not outlive the session
		if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
			s.hls.stopUser(u.ID, c.Value) // Safari / iOS web playbacks of this sign-in
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: secureRequest(r), SameSite: http.SameSiteLaxMode}) // #nosec G124 -- cookie deletion, same attributes
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, currentUser(r))
}

func (s *Server) changeMyPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	u := currentUser(r)
	if !s.askPassword(w, r, in.Current, "mot de passe actuel incorrect") {
		return
	}
	if err := s.st.SetPassword(r.Context(), u.ID, in.New); err != nil {
		if errors.Is(err, store.ErrWeakPassword) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		fail(w, err)
		return
	}
	// After the change: no new token can be obtained with a session that is now closed.
	s.tokens.revoke(u.ID)
	s.hls.stopUser(u.ID, "")
	if err := s.startSession(w, r, u); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func tooManyAttempts(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(wait.Round(time.Second)/time.Second)))
	http.Error(w, "trop d'essais, réessayez dans quelques instants", http.StatusTooManyRequests)
}

// askPassword checks the signed-in account's password, or answers the error (wrong: its message). Attempts are
// limited: neither a stolen session nor a kids profile guesses it this way.
func (s *Server) askPassword(w http.ResponseWriter, r *http.Request, password, wrong string) bool {
	u := currentUser(r)
	try := attempt{"pwd:" + strconv.FormatInt(u.ID, 10), 5}
	if d := s.limit.reserve(try); d > 0 {
		tooManyAttempts(w, d)
		return false
	}
	if !takeSlot(r) {
		s.limit.refund(try)
		return false
	}
	_, err := s.st.Authenticate(r.Context(), u.Username, password)
	releaseSlot()
	if err != nil {
		http.Error(w, wrong, http.StatusForbidden)
		return false
	}
	s.limit.reset(try.key)
	return true
}

// takeSlot reserves one of the password hashing slots (bcrypt, expensive); false if the request is abandoned.
func takeSlot(r *http.Request) bool {
	select {
	case loginSlots <- struct{}{}:
		return true
	case <-r.Context().Done():
		return false
	}
}

func releaseSlot() { <-loginSlots }
