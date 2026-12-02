package api

import (
	"context"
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

// publicAPI liste les routes accessibles sans session.
func publicAPI(r *http.Request) bool {
	switch r.URL.Path {
	case "/api/setup", "/api/login", "/api/health", "/api/openapi.yaml":
		return true
	}
	// Segments HLS : le lecteur vidéo d'iOS les demande lui-même, sans toujours joindre les cookies du navigateur.
	// L'identifiant de session (128 bits aléatoires, remis au seul compte qui l'a ouverte, valable le temps de la
	// lecture) tient lieu d'autorisation ; voir hlsFile.
	if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/hls/") {
		return true
	}
	// Lien d'invitation : ouvert par une personne qui n'a pas encore de compte.
	return strings.HasPrefix(r.URL.Path, "/api/invite/")
}

// withAuth exige une session pour /api/* (sauf routes publiques) et un administrateur pour /api/admin/*.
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
		// Lecteur natif de l'application iOS : jeton de lecture à la place du cookie (voir playtoken.go).
		if t := r.URL.Query().Get("t"); t != "" && currentUser(r) == nil && r.Method == http.MethodGet {
			if uid, ok := s.tokens.check(t, r.URL.Path); ok {
				if u, err := s.st.User(r.Context(), uid); err == nil && u != nil {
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
		// Profil enfant : pas d'administration, même sur le compte d'un administrateur (ticket #22).
		if strings.HasPrefix(r.URL.Path, "/api/admin/") && s.kidsRefused(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// sameOrigin bloque les requêtes d'écriture venues d'un autre site (en plus du cookie SameSite=Lax).
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	o := strings.TrimPrefix(strings.TrimPrefix(origin, "https://"), "http://")
	// Derrière un reverse proxy, l'hôte public peut n'apparaître que dans X-Forwarded-Host.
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
	// Secure dès que la connexion est en HTTPS (proxy inverse) ; en HTTP sur le réseau local, le cookie ne passerait pas.
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- HttpOnly, SameSite=Lax, Secure selon la connexion
		Name: sessionCookie, Value: token, Path: "/", Expires: exp, MaxAge: int(sessionTTL.Seconds()),
		HttpOnly: true, Secure: secureRequest(r), SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// limiter freine les essais de mot de passe : 5 échecs par identifiant, puis blocage croissant.
type limiter struct {
	mu   sync.Mutex
	fail map[string]*attempts
}

type attempts struct {
	n     int
	until time.Time
}

func (l *limiter) blocked(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.fail[key]
	if a == nil {
		return 0
	}
	return time.Until(a.until)
}

// loginSlots : vérifications de mot de passe simultanées au plus.
var loginSlots = make(chan struct{}, 2)

func (l *limiter) failed(key string) { l.failedN(key, 5) }

// failedN compte un échec ; au-delà de limit échecs, blocage croissant (30 s de plus par échec, 15 min au plus).
func (l *limiter) failedN(key string, limit int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.fail) > 10000 {
		// Beaucoup d'identifiants essayés : on oublie ceux qui ne sont plus bloqués.
		for k, a := range l.fail {
			if time.Now().After(a.until) {
				delete(l.fail, k)
			}
		}
	}
	a := l.fail[key]
	if a == nil {
		a = &attempts{}
		l.fail[key] = a
	}
	a.n++
	if a.n >= limit {
		a.until = time.Now().Add(time.Duration(min(a.n-limit+1, 30)) * 30 * time.Second)
	}
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fail, key)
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
	// Assistant déjà fait : refus immédiat, sans calcul de mot de passe (bcrypt) qu'un inconnu pourrait multiplier.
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
	// Blocage par appareil et identifiant : un inconnu ne peut pas bloquer le compte de l'administrateur depuis
	// ailleurs ; un appareil qui essaie beaucoup d'identifiants est freiné à part.
	ip := clientIP(r)
	key := ip + "|" + strings.ToLower(strings.TrimSpace(in.Username))
	user := "user:" + strings.ToLower(strings.TrimSpace(in.Username))
	if d := max(s.limit.blocked(key), s.limit.blocked("ip:"+ip), s.limit.blocked(user)); d > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(d.Round(time.Second)/time.Second)))
		http.Error(w, "trop d'essais, réessayez dans quelques instants", http.StatusTooManyRequests)
		return
	}
	// Vérifications de mot de passe (bcrypt, coûteuses) limitées en parallèle : un afflux d'essais ne sature pas le NAS.
	if !takeSlot(r) {
		return
	}
	defer releaseSlot()
	u, err := s.st.Authenticate(r.Context(), in.Username, in.Password)
	if errors.Is(err, store.ErrBadCredential) {
		s.limit.failed(key)
		s.limit.failedN("ip:"+ip, 20)
		// Par identifiant, toutes adresses confondues : des essais venus de nombreuses adresses sont freinés aussi.
		s.limit.failedN(user, 50)
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.limit.reset(key)
	s.limit.reset("ip:" + ip)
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
		s.tokens.revoke(u.ID) // jetons de lecture du lecteur natif : ils ne survivent pas à la session
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: secureRequest(r), SameSite: http.SameSiteLaxMode}) // #nosec G124 -- effacement du cookie, mêmes attributs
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
	// Essais du mot de passe actuel limités (session volée : pas de recherche du mot de passe par ce biais).
	key := "pwd:" + strconv.FormatInt(u.ID, 10)
	if d := s.limit.blocked(key); d > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(d.Round(time.Second)/time.Second)))
		http.Error(w, "trop d'essais, réessayez dans quelques instants", http.StatusTooManyRequests)
		return
	}
	if !takeSlot(r) {
		return
	}
	_, err := s.st.Authenticate(r.Context(), u.Username, in.Current)
	releaseSlot()
	if err != nil {
		s.limit.failed(key)
		http.Error(w, "mot de passe actuel incorrect", http.StatusForbidden)
		return
	}
	s.limit.reset(key)
	s.tokens.revoke(u.ID)
	if err := s.st.SetPassword(r.Context(), u.ID, in.New); err != nil {
		if errors.Is(err, store.ErrWeakPassword) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		fail(w, err)
		return
	}
	if err := s.startSession(w, r, u); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// takeSlot réserve une des places de calcul de mot de passe (bcrypt, coûteux) ; faux si la requête est abandonnée.
func takeSlot(r *http.Request) bool {
	select {
	case loginSlots <- struct{}{}:
		return true
	case <-r.Context().Done():
		return false
	}
}

func releaseSlot() { <-loginSlots }
