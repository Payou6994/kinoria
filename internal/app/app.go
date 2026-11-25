// Package app tient la configuration modifiable depuis l'administration et orchestre les tâches de fond.
package app

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"kinoria/internal/catalog"
	"kinoria/internal/dispatcharr"
	"kinoria/internal/source"
	"kinoria/internal/store"
	"kinoria/internal/tmdb"
	"kinoria/internal/xtream"
)

// Settings est la configuration serveur stockée en base.
type Settings struct {
	SourceKind          string // « dispatcharr » (défaut) ou « xtream »
	DispatcharrURL      string
	DispatcharrUser     string
	DispatcharrPassword string
	XtreamURL           string
	XtreamUser          string
	XtreamPassword      string
	XtreamUserAgent     string
	TMDBKey             string
	TMDBLanguage        string
	SyncInterval        time.Duration
	ExcludeGenres       []string
	ExcludeCategories   []string // catégories du fournisseur à ne pas importer (sources Xtream), par nom
	MaxStreams          int      // lectures simultanées maximum ; 0 : limite du compte Xtream (aucune avec Dispatcharr)
	VersionRules        string   // règles « motif=ÉTIQUETTE », une par ligne, appliquées aux catégories et noms
}

// DefaultVersionRules sont les étiquettes ajoutées aux versions quand l'administrateur n'en a pas défini.
const DefaultVersionRules = "VOSTFR|VOST=VOSTFR\nMULTI=MULTI\nVFQ|QU[EÉ]BEC=VFQ"

const (
	kSourceKind      = "source_kind"
	kXtreamURL       = "xtream_url"
	kXtreamUser      = "xtream_user"
	kXtreamPass      = "xtream_password"
	kXtreamUA        = "xtream_user_agent"
	kDispatcharrURL  = "dispatcharr_url"
	kDispatcharrUser = "dispatcharr_user"
	kDispatcharrPass = "dispatcharr_password"
	kTMDBKey         = "tmdb_key"
	kTMDBLanguage    = "tmdb_language"
	kSyncInterval    = "sync_interval"
	kExcludeGenres   = "exclude_genres"
	kExcludeCats     = "exclude_categories"
	kMaxStreams      = "max_streams"
	kVersionRules    = "version_rules"
	kLastSync        = "last_sync" // date de la dernière sync réussie (RFC 3339), hors réglages modifiables
)

func (s Settings) DispatcharrReady() bool {
	return s.DispatcharrURL != "" && s.DispatcharrUser != "" && s.DispatcharrPassword != ""
}

func (s Settings) XtreamReady() bool {
	return s.XtreamURL != "" && s.XtreamUser != "" && s.XtreamPassword != ""
}

// SourceReady indique si la source choisie est configurée.
func (s Settings) SourceReady() bool {
	if s.SourceKind == "xtream" {
		return s.XtreamReady()
	}
	return s.DispatcharrReady()
}

func fromMap(m map[string]string) Settings {
	s := Settings{
		SourceKind:          m[kSourceKind],
		XtreamURL:           m[kXtreamURL],
		XtreamUser:          m[kXtreamUser],
		XtreamPassword:      m[kXtreamPass],
		XtreamUserAgent:     m[kXtreamUA],
		DispatcharrURL:      m[kDispatcharrURL],
		DispatcharrUser:     m[kDispatcharrUser],
		DispatcharrPassword: m[kDispatcharrPass],
		TMDBKey:             m[kTMDBKey],
		TMDBLanguage:        m[kTMDBLanguage],
		SyncInterval:        6 * time.Hour,
		ExcludeGenres:       splitList(m[kExcludeGenres]),
		ExcludeCategories:   splitLines(m[kExcludeCats]),
		VersionRules:        m[kVersionRules],
	}
	if n, err := strconv.Atoi(m[kMaxStreams]); err == nil && n > 0 {
		s.MaxStreams = n
	}
	if _, ok := m[kVersionRules]; !ok {
		s.VersionRules = DefaultVersionRules
	}
	if s.TMDBLanguage == "" {
		s.TMDBLanguage = "fr-FR"
	}
	switch {
	case s.SourceKind == "xtream" || s.SourceKind == "dispatcharr":
	case s.DispatcharrURL != "":
		// Installation antérieure aux sources Xtream : elle garde Dispatcharr tant qu'on ne change pas.
		s.SourceKind = "dispatcharr"
	default:
		s.SourceKind = "xtream" // source par défaut
	}
	if d, err := time.ParseDuration(m[kSyncInterval]); err == nil && d >= 15*time.Minute {
		s.SyncInterval = d
	}
	return s
}

func (s Settings) toMap() map[string]string {
	return map[string]string{
		kSourceKind:      s.SourceKind,
		kXtreamURL:       s.XtreamURL,
		kXtreamUser:      s.XtreamUser,
		kXtreamPass:      s.XtreamPassword,
		kXtreamUA:        s.XtreamUserAgent,
		kDispatcharrURL:  s.DispatcharrURL,
		kDispatcharrUser: s.DispatcharrUser,
		kDispatcharrPass: s.DispatcharrPassword,
		kTMDBKey:         s.TMDBKey,
		kTMDBLanguage:    s.TMDBLanguage,
		kSyncInterval:    s.SyncInterval.String(),
		kExcludeGenres:   strings.Join(s.ExcludeGenres, ","),
		kExcludeCats:     strings.Join(s.ExcludeCategories, "\n"),
		kMaxStreams:      strconv.Itoa(s.MaxStreams),
		kVersionRules:    s.VersionRules,
	}
}

// splitLines découpe une liste enregistrée ligne par ligne (les noms de catégorie peuvent contenir des virgules).
func splitLines(v string) []string {
	var out []string
	for _, l := range strings.Split(v, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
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
	switch s.SourceKind {
	case "":
		s.SourceKind = "xtream" // par défaut ; Dispatcharr seulement s'il est le seul configuré
		if s.DispatcharrURL != "" && s.XtreamURL == "" {
			s.SourceKind = "dispatcharr"
		}
	case "dispatcharr", "xtream":
	default:
		return errors.New("type de source inconnu (dispatcharr ou xtream)")
	}
	s.XtreamURL = strings.TrimRight(strings.TrimSpace(s.XtreamURL), "/")
	if s.XtreamURL != "" {
		u, err := url.Parse(s.XtreamURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("URL Xtream invalide (http://hôte:port attendu)")
		}
	}
	s.XtreamUser = strings.TrimSpace(s.XtreamUser)
	s.XtreamUserAgent = strings.TrimSpace(s.XtreamUserAgent)
	s.TMDBKey = strings.TrimSpace(s.TMDBKey)
	if s.TMDBLanguage = strings.TrimSpace(s.TMDBLanguage); s.TMDBLanguage == "" {
		s.TMDBLanguage = "fr-FR"
	}
	if s.MaxStreams < 0 || s.MaxStreams > 20 {
		return errors.New("lectures simultanées : entre 0 (automatique) et 20")
	}
	if _, err := catalog.ParseRules(s.VersionRules); err != nil {
		return err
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
	src      source.Source
	tm       *tmdb.Client
	trend    TaskStatus
	acc      accountCache

	wakeSync  chan struct{}
	wakeTrend chan struct{}
	wakeTMDB  chan struct{}
	enriching atomic.Bool
}

type TaskStatus struct {
	At    time.Time `json:"at,omitempty"`
	Error string    `json:"error,omitempty"`
}

// New charge la configuration ; sur une base vide, elle enregistre les réglages par défaut donnés.
func New(ctx context.Context, st *store.Store, defaults Settings) (*App, error) {
	m, err := st.Settings(ctx)
	if err != nil {
		return nil, err
	}
	if len(m) == 0 {
		if err := defaults.Validate(); err != nil {
			defaults.SyncInterval = 6 * time.Hour
		}
		if err := st.SaveSettings(ctx, defaults.toMap()); err != nil {
			return nil, err
		}
		m = defaults.toMap()
	}
	a := &App{st: st, wakeSync: make(chan struct{}, 1), wakeTrend: make(chan struct{}, 1), wakeTMDB: make(chan struct{}, 1)}
	a.apply(fromMap(m))
	a.Syncer = catalog.NewSyncer(st, func() (source.Source, catalog.Options) {
		a.mu.RLock()
		defer a.mu.RUnlock()
		ex := make([]string, len(a.settings.ExcludeGenres))
		for i, g := range a.settings.ExcludeGenres {
			ex[i] = strings.ToLower(g)
		}
		return a.src, catalog.Options{ExcludeGenres: ex, ExcludeCategories: a.settings.ExcludeCategories}
	})
	// L'enrichissement TMDb tourne à part (enrichLoop) : la synchro le réveille et rend la main tout de suite.
	a.Syncer.OnSynced(func(context.Context) { notify(a.wakeTMDB) })
	return a, nil
}

func (a *App) apply(s Settings) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.settings = s
	a.src, a.tm = nil, nil
	switch {
	case s.SourceKind == "xtream" && s.XtreamReady():
		a.src = xtream.New(xtream.Config{URL: s.XtreamURL, Username: s.XtreamUser, Password: s.XtreamPassword, UserAgent: s.XtreamUserAgent})
	case s.SourceKind != "xtream" && s.DispatcharrReady():
		a.src = dispatcharr.New(s.DispatcharrURL, s.DispatcharrUser, s.DispatcharrPassword)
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

// Source renvoie la source courante (nil si elle n'est pas configurée).
func (a *App) Source() source.Source {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.src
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
	if old.SourceReady() && sourceIdentity(old) != sourceIdentity(s) {
		// Autre source : ses identifiants n'ont rien en commun avec les titres actuels. Catalogue reconstruit,
		// Ma liste mise de côté puis rattachée après la synchro (voir store.ResetCatalog).
		slog.Info("changement de source : reconstruction du catalogue", "avant", old.SourceKind, "après", s.SourceKind)
		if err := a.st.ResetCatalog(ctx); err != nil {
			return err
		}
		_ = a.st.SaveSettings(ctx, map[string]string{kLastSync: ""})
	}
	a.apply(s)
	if old.SourceKind != s.SourceKind || old.DispatcharrURL != s.DispatcharrURL || old.DispatcharrUser != s.DispatcharrUser ||
		old.DispatcharrPassword != s.DispatcharrPassword || old.XtreamURL != s.XtreamURL || old.XtreamUser != s.XtreamUser ||
		old.XtreamPassword != s.XtreamPassword || old.TMDBKey != s.TMDBKey || old.TMDBLanguage != s.TMDBLanguage ||
		strings.Join(old.ExcludeCategories, "\n") != strings.Join(s.ExcludeCategories, "\n") {
		a.WakeSync()
	}
	if old.TMDBKey != s.TMDBKey {
		notify(a.wakeTrend)
		notify(a.wakeTMDB)
	}
	return nil
}

// FreshAccount interroge le compte Xtream sans cache (nil avec une autre source) : sert à vérifier, avant une nouvelle
// lecture, qu'une connexion de l'abonnement est libre (TV ou autres appareils compris).
func (a *App) FreshAccount(ctx context.Context) (*xtream.Account, error) {
	xc, ok := a.Source().(*xtream.Client)
	if !ok || xc == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	acc, err := xc.Account(ctx)
	if err != nil {
		return nil, err
	}
	a.acc.mu.Lock()
	a.acc.at, a.acc.key, a.acc.acc, a.acc.err = time.Now(), sourceIdentity(a.Settings()), acc, nil
	a.acc.mu.Unlock()
	return &acc, nil
}

// sourceIdentity identifie le catalogue d'une source : changer de type, de serveur ou de compte le reconstruit.
func sourceIdentity(s Settings) string {
	if s.SourceKind == "xtream" {
		return "xtream|" + s.XtreamURL + "|" + s.XtreamUser
	}
	return "dispatcharr|" + s.DispatcharrURL + "|" + s.DispatcharrUser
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
// Au démarrage, la sync n'est pas relancée si la dernière réussie date de moins d'un intervalle :
// un simple redémarrage du conteneur ne relit plus tout le catalogue de Dispatcharr.
func (a *App) Run(ctx context.Context) {
	go a.trendingLoop(ctx)
	go a.enrichLoop(ctx)
	retry := time.Minute
	startup := true
	for {
		wait := a.Settings().SyncInterval
		skip := false
		if startup {
			startup = false
			if last := a.lastSync(ctx); !last.IsZero() && time.Since(last) < wait {
				skip, wait = true, wait-time.Since(last)
				slog.Info("sync au démarrage inutile", "dernière", last.Format(time.DateTime), "prochaine dans", wait.Round(time.Minute))
			}
		}
		if !skip && a.Settings().SourceReady() {
			a.Syncer.Run(ctx)
			if a.Syncer.Status().Error != "" {
				wait = min(retry, wait)
				retry *= 2
			} else {
				retry = time.Minute
				if err := a.st.SaveSettings(ctx, map[string]string{kLastSync: time.Now().UTC().Format(time.RFC3339)}); err != nil {
					slog.Warn("sync : date non enregistrée", "err", err)
				}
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

// lastSync renvoie la date de la dernière sync réussie (zéro si inconnue).
func (a *App) lastSync(ctx context.Context) time.Time {
	m, err := a.st.Settings(ctx)
	if err != nil {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339, m[kLastSync])
	return t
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

// enrichLoop complète les fiches TMDb en tâche de fond : au démarrage, après chaque synchro, quand la clé change, et
// une fois par heure pour rattraper les échecs réseau. Les titres visibles passent d'abord (store.PendingEnrich).
func (a *App) enrichLoop(ctx context.Context) {
	notify(a.wakeTMDB)
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.wakeTMDB:
		case <-time.After(time.Hour):
		}
		if tm := a.TMDB(); tm != nil {
			a.enriching.Store(true)
			tm.Enrich(ctx, a.st)
			a.enriching.Store(false)
		}
	}
}

// EnrichStatus : état de l'enrichissement TMDb pour l'administration.
type EnrichStatus struct {
	Running bool `json:"running"`
	Total   int  `json:"total"`   // titres avec un identifiant TMDb
	Pending int  `json:"pending"` // titres encore à enrichir
}

func (a *App) EnrichStatus(ctx context.Context) EnrichStatus {
	total, pending, _ := a.st.EnrichCounts(ctx)
	return EnrichStatus{Running: a.enriching.Load(), Total: total, Pending: pending}
}
