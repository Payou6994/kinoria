// Package app tient la configuration modifiable depuis l'administration et orchestre les tâches de fond.
package app

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"bingarr/internal/catalog"
	"bingarr/internal/dispatcharr"
	"bingarr/internal/store"
	"bingarr/internal/tmdb"
)

// Settings est la configuration serveur stockée en base.
type Settings struct {
	DispatcharrURL      string
	DispatcharrUser     string
	DispatcharrPassword string
	TMDBKey             string
	TMDBLanguage        string
	SyncInterval        time.Duration
	ExcludeGenres       []string
}

const (
	kDispatcharrURL  = "dispatcharr_url"
	kDispatcharrUser = "dispatcharr_user"
	kDispatcharrPass = "dispatcharr_password"
	kTMDBKey         = "tmdb_key"
	kTMDBLanguage    = "tmdb_language"
	kSyncInterval    = "sync_interval"
	kExcludeGenres   = "exclude_genres"
)

func (s Settings) DispatcharrReady() bool {
	return s.DispatcharrURL != "" && s.DispatcharrUser != "" && s.DispatcharrPassword != ""
}

func fromMap(m map[string]string) Settings {
	s := Settings{
		DispatcharrURL:      m[kDispatcharrURL],
		DispatcharrUser:     m[kDispatcharrUser],
		DispatcharrPassword: m[kDispatcharrPass],
		TMDBKey:             m[kTMDBKey],
		TMDBLanguage:        m[kTMDBLanguage],
		SyncInterval:        6 * time.Hour,
		ExcludeGenres:       splitList(m[kExcludeGenres]),
	}
	if s.TMDBLanguage == "" {
		s.TMDBLanguage = "fr-FR"
	}
	if d, err := time.ParseDuration(m[kSyncInterval]); err == nil && d >= 15*time.Minute {
		s.SyncInterval = d
	}
	return s
}

func (s Settings) toMap() map[string]string {
	return map[string]string{
		kDispatcharrURL:  s.DispatcharrURL,
		kDispatcharrUser: s.DispatcharrUser,
		kDispatcharrPass: s.DispatcharrPassword,
		kTMDBKey:         s.TMDBKey,
		kTMDBLanguage:    s.TMDBLanguage,
		kSyncInterval:    s.SyncInterval.String(),
		kExcludeGenres:   strings.Join(s.ExcludeGenres, ","),
	}
}

func splitList(v string) []string {
	var out []string
	for _, g := range strings.Split(v, ",") {
		if g = strings.TrimSpace(g); g != "" {
			out = append(out, g)
		}
	}
	return out
}

// Validate normalise et contrôle la configuration avant enregistrement.
func (s *Settings) Validate() error {
	s.DispatcharrURL = strings.TrimRight(strings.TrimSpace(s.DispatcharrURL), "/")
	if s.DispatcharrURL != "" {
		u, err := url.Parse(s.DispatcharrURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("URL Dispatcharr invalide (http://hôte:port attendu)")
		}
	}
	s.DispatcharrUser = strings.TrimSpace(s.DispatcharrUser)
	s.TMDBKey = strings.TrimSpace(s.TMDBKey)
	if s.TMDBLanguage = strings.TrimSpace(s.TMDBLanguage); s.TMDBLanguage == "" {
		s.TMDBLanguage = "fr-FR"
	}
	if s.SyncInterval < 15*time.Minute || s.SyncInterval > 7*24*time.Hour {
		return errors.New("fréquence de synchronisation entre 15 min et 7 jours")
	}
	return nil
}

// App détient la configuration courante et les clients qui en dépendent.
type App struct {
	st     *store.Store
	Syncer *catalog.Syncer

	mu       sync.RWMutex
	settings Settings
	dc       *dispatcharr.Client
	tm       *tmdb.Client
	trend    TaskStatus

	wakeSync  chan struct{}
	wakeTrend chan struct{}
}

type TaskStatus struct {
	At    time.Time `json:"at,omitempty"`
	Error string    `json:"error,omitempty"`
}

// New charge la configuration ; au premier démarrage, elle reprend les valeurs des variables d'environnement.
func New(ctx context.Context, st *store.Store, envDefaults Settings) (*App, error) {
	m, err := st.Settings(ctx)
	if err != nil {
		return nil, err
	}
	if len(m) == 0 {
		if err := envDefaults.Validate(); err != nil {
			envDefaults.SyncInterval = 6 * time.Hour
		}
		if err := st.SaveSettings(ctx, envDefaults.toMap()); err != nil {
			return nil, err
		}
		m = envDefaults.toMap()
		if envDefaults.DispatcharrReady() || envDefaults.TMDBKey != "" {
			slog.Info("configuration initiale reprise des variables d'environnement")
		}
	}
	a := &App{st: st, wakeSync: make(chan struct{}, 1), wakeTrend: make(chan struct{}, 1)}
	a.apply(fromMap(m))
	a.Syncer = catalog.NewSyncer(st, func() (*dispatcharr.Client, []string) {
		a.mu.RLock()
		defer a.mu.RUnlock()
		ex := make([]string, len(a.settings.ExcludeGenres))
		for i, g := range a.settings.ExcludeGenres {
			ex[i] = strings.ToLower(g)
		}
		return a.dc, ex
	})
	a.Syncer.OnSynced(func(ctx context.Context) {
		if tm := a.TMDB(); tm != nil {
			tm.Enrich(ctx, st)
		}
	})
	return a, nil
}

func (a *App) apply(s Settings) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.settings = s
	a.dc, a.tm = nil, nil
	if s.DispatcharrReady() {
		a.dc = dispatcharr.New(s.DispatcharrURL, s.DispatcharrUser, s.DispatcharrPassword)
	}
	if s.TMDBKey != "" {
		a.tm = tmdb.New(s.TMDBKey, s.TMDBLanguage)
	}
}

func (a *App) Settings() Settings {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.settings
}

// Dispatcharr renvoie le client courant (nil si Dispatcharr n'est pas configuré).
func (a *App) Dispatcharr() *dispatcharr.Client {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.dc
}

func (a *App) TMDB() *tmdb.Client {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.tm
}

func (a *App) TrendingStatus() TaskStatus {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.trend
}

// Update enregistre la configuration et relance aussitôt synchronisation et tendance si leurs paramètres ont changé.
func (a *App) Update(ctx context.Context, s Settings) error {
	if err := s.Validate(); err != nil {
		return err
	}
	if err := a.st.SaveSettings(ctx, s.toMap()); err != nil {
		return err
	}
	old := a.Settings()
	a.apply(s)
	if old.DispatcharrURL != s.DispatcharrURL || old.DispatcharrUser != s.DispatcharrUser ||
		old.DispatcharrPassword != s.DispatcharrPassword || old.TMDBKey != s.TMDBKey || old.TMDBLanguage != s.TMDBLanguage {
		a.WakeSync()
	}
	if old.TMDBKey != s.TMDBKey {
		notify(a.wakeTrend)
	}
	return nil
}

func notify(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// WakeSync demande une synchronisation immédiate.
func (a *App) WakeSync() { notify(a.wakeSync) }

// TestDispatcharr essaie une configuration (le mot de passe vide reprend celui enregistré).
func (a *App) TestDispatcharr(ctx context.Context, baseURL, user, password string) (int, int, error) {
	if password == "" {
		password = a.Settings().DispatcharrPassword
	}
	s := Settings{DispatcharrURL: baseURL, SyncInterval: time.Hour}
	if err := s.Validate(); err != nil {
		return 0, 0, err
	}
	if s.DispatcharrURL == "" || user == "" || password == "" {
		return 0, 0, errors.New("URL, utilisateur et mot de passe requis")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return dispatcharr.New(s.DispatcharrURL, strings.TrimSpace(user), password).Test(ctx)
}

// TestTMDB essaie une clé (vide : celle enregistrée).
func (a *App) TestTMDB(ctx context.Context, key string) error {
	if key = strings.TrimSpace(key); key == "" {
		key = a.Settings().TMDBKey
	}
	if key == "" {
		return errors.New("aucune clé TMDb")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return tmdb.New(key, "fr-FR").Test(ctx)
}

// Run synchronise à intervalle régulier (relance anticipée après un échec) et rafraîchit la tendance chaque jour.
func (a *App) Run(ctx context.Context) {
	go a.trendingLoop(ctx)
	retry := time.Minute
	for {
		wait := a.Settings().SyncInterval
		if a.Settings().DispatcharrReady() {
			a.Syncer.Run(ctx)
			if a.Syncer.Status().Error != "" {
				wait = min(retry, wait)
				retry *= 2
			} else {
				retry = time.Minute
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-a.wakeSync:
		case <-time.After(wait):
		}
	}
}

func (a *App) trendingLoop(ctx context.Context) {
	for {
		wait := 24 * time.Hour
		if tm := a.TMDB(); tm != nil {
			err := tm.RefreshTrending(ctx, a.st)
			a.mu.Lock()
			a.trend = TaskStatus{At: time.Now()}
			if err != nil {
				a.trend.Error = err.Error()
				wait = time.Hour
				slog.Warn("tmdb: tendance", "err", err)
			}
			a.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-a.wakeTrend:
		case <-time.After(wait):
		}
	}
}
