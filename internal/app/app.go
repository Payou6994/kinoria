// Package app holds the configuration editable from the administration and orchestrates background tasks.
package app

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"kinoria/internal/catalog"
	"kinoria/internal/source"
	"kinoria/internal/store"
	"kinoria/internal/tmdb"
	"kinoria/internal/xtream"
)

// Settings is the server configuration stored in the database.
type Settings struct {
	XtreamURL         string
	XtreamUser        string
	XtreamPassword    string
	XtreamUserAgent   string
	TMDBKey           string
	TMDBLanguage      string
	SyncInterval      time.Duration
	ExcludeGenres     []string
	ExcludeCategories []string // provider categories not to import, by name
	MaxStreams        int      // maximum simultaneous playbacks; 0: the Xtream account's limit
	VersionRules      string   // "pattern=LABEL" rules, one per line, applied to categories and names
	GuideURL          string   // external XMLTV program guide; empty: the provider's
	PrimaryPosition   int      // preference order of source #1 among the sources (ticket #28)
}

// DefaultVersionRules are the labels added to versions when the administrator has not defined any.
const DefaultVersionRules = "VOSTFR|VOST=VOSTFR\nMULTI=MULTI\nVFQ|QU[EÉ]BEC=VFQ"

const (
	kXtreamURL     = "xtream_url"
	kXtreamUser    = "xtream_user"
	kXtreamPass    = "xtream_password"
	kXtreamUA      = "xtream_user_agent"
	kTMDBKey       = "tmdb_key"
	kTMDBLanguage  = "tmdb_language"
	kSyncInterval  = "sync_interval"
	kExcludeGenres = "exclude_genres"
	kExcludeCats   = "exclude_categories"
	kMaxStreams    = "max_streams"
	kVersionRules  = "version_rules"
	kGuideURL      = "guide_url"
	kPrimaryPos    = "source1_position"
	kLastSync      = "last_sync" // date of the last successful sync (RFC 3339), not an editable setting
)

// SourceReady reports whether the provider account is configured.
func (s Settings) SourceReady() bool {
	return s.XtreamURL != "" && s.XtreamUser != "" && s.XtreamPassword != ""
}

func fromMap(m map[string]string) Settings {
	s := Settings{
		XtreamURL:         m[kXtreamURL],
		XtreamUser:        m[kXtreamUser],
		XtreamPassword:    m[kXtreamPass],
		XtreamUserAgent:   m[kXtreamUA],
		TMDBKey:           m[kTMDBKey],
		TMDBLanguage:      m[kTMDBLanguage],
		SyncInterval:      6 * time.Hour,
		ExcludeGenres:     splitList(m[kExcludeGenres]),
		ExcludeCategories: splitLines(m[kExcludeCats]),
		VersionRules:      m[kVersionRules],
		GuideURL:          m[kGuideURL],
	}
	if n, err := strconv.Atoi(m[kMaxStreams]); err == nil && n > 0 {
		s.MaxStreams = n
	}
	if n, err := strconv.Atoi(m[kPrimaryPos]); err == nil {
		s.PrimaryPosition = n
	}
	if _, ok := m[kVersionRules]; !ok {
		s.VersionRules = DefaultVersionRules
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
		kXtreamURL:     s.XtreamURL,
		kXtreamUser:    s.XtreamUser,
		kXtreamPass:    s.XtreamPassword,
		kXtreamUA:      s.XtreamUserAgent,
		kTMDBKey:       s.TMDBKey,
		kTMDBLanguage:  s.TMDBLanguage,
		kSyncInterval:  s.SyncInterval.String(),
		kExcludeGenres: strings.Join(s.ExcludeGenres, ","),
		kExcludeCats:   strings.Join(s.ExcludeCategories, "\n"),
		kMaxStreams:    strconv.Itoa(s.MaxStreams),
		kVersionRules:  s.VersionRules,
		kGuideURL:      s.GuideURL,
		kPrimaryPos:    strconv.Itoa(s.PrimaryPosition),
	}
}

// splitLines splits a list stored one item per line (category names may contain commas).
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

// Validate normalizes and checks the configuration before saving.
func (s *Settings) Validate() error {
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
	s.GuideURL = strings.TrimSpace(s.GuideURL)
	if s.GuideURL != "" {
		u, err := url.Parse(s.GuideURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("adresse du guide des programmes invalide (http:// ou https:// attendu)")
		}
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

// App holds the current configuration and the clients that depend on it.
type App struct {
	st     *store.Store
	Syncer *catalog.Syncer

	mu       sync.RWMutex
	settings Settings

	enrichMu                   sync.Mutex // TMDb enrichment counts, kept a few seconds
	enrichTotal, enrichPending int
	enrichAt                   time.Time
	src                        source.Source // source #1 (account from the settings)
	extra                      extraState    // additional sources (#2, 3…)
	accs                       accounts
	tm                         *tmdb.Client
	trend                      TaskStatus
	acc                        accountCache

	wakeSync  chan struct{}
	wakeTrend chan struct{}
	wakeTMDB  chan struct{}
	enriching atomic.Bool
}

type TaskStatus struct {
	At    time.Time `json:"at,omitempty"`
	Error string    `json:"error,omitempty"`
}

// New loads the configuration; on an empty database, it saves the given default settings.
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
	if err := a.ReloadSources(ctx); err != nil {
		return nil, err
	}
	a.Syncer = catalog.NewSyncer(st, func() ([]catalog.Entry, catalog.Options) {
		srcs := a.Sources()
		a.mu.RLock()
		defer a.mu.RUnlock()
		ex := make([]string, len(a.settings.ExcludeGenres))
		for i, g := range a.settings.ExcludeGenres {
			ex[i] = strings.ToLower(g)
		}
		return srcs, catalog.Options{ExcludeGenres: ex, ExcludeCategories: a.settings.ExcludeCategories, GuideURL: a.settings.GuideURL}
	})
	// TMDb enrichment runs separately (enrichLoop): the sync wakes it up and returns immediately.
	a.Syncer.OnSynced(func(context.Context) { notify(a.wakeTMDB) })
	return a, nil
}

func (a *App) apply(s Settings) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.settings = s
	a.src, a.tm = nil, nil
	if s.SourceReady() {
		a.src = xtream.New(xtream.Config{URL: s.XtreamURL, Username: s.XtreamUser, Password: s.XtreamPassword, UserAgent: s.XtreamUserAgent})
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

// Source returns the source seen by playback and details (nil if none is configured): a dispatcher to the
// source of each stream (router), which behaves as a single source.
func (a *App) Source() source.Source {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.src == nil && len(a.extra.clients) == 0 {
		return nil
	}
	return router{a}
}

// primary returns the client of source #1 (account from the settings), nil if it is not configured.
func (a *App) primary() source.Source {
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

// Update saves the configuration and immediately restarts sync and trending if their parameters changed.
func (a *App) Update(ctx context.Context, s Settings) error {
	if err := s.Validate(); err != nil {
		return err
	}
	if err := a.st.SaveSettings(ctx, s.toMap()); err != nil {
		return err
	}
	old := a.Settings()
	if old.SourceReady() && sourceIdentity(old) != sourceIdentity(s) {
		// Another source: its IDs have nothing in common with the current titles. Catalog rebuilt,
		// My List set aside then reattached after the sync (see store.ResetCatalog).
		slog.Info("provider account changed: rebuilding the catalog")
		if err := a.st.ResetCatalog(ctx); err != nil {
			return err
		}
		_ = a.st.SaveSettings(ctx, map[string]string{kLastSync: ""})
	}
	a.apply(s)
	if old.GuideURL != s.GuideURL {
		// Another guide: reread at the next sync, without waiting 12 h.
		if err := a.st.SetGuideAt(ctx, time.Time{}); err != nil {
			return err
		}
		a.WakeSync()
	}
	if old.XtreamURL != s.XtreamURL || old.XtreamUser != s.XtreamUser || old.XtreamPassword != s.XtreamPassword ||
		old.XtreamUserAgent != s.XtreamUserAgent || old.TMDBKey != s.TMDBKey || old.TMDBLanguage != s.TMDBLanguage ||
		strings.Join(old.ExcludeCategories, "\n") != strings.Join(s.ExcludeCategories, "\n") {
		a.WakeSync()
	}
	if old.TMDBKey != s.TMDBKey {
		notify(a.wakeTrend)
		notify(a.wakeTMDB)
	}
	return nil
}

// FreshAccount queries the Xtream account without cache (nil without a source): used to check, before a new
// playback, that a subscription connection is free (TV or other devices included).
func (a *App) FreshAccount(ctx context.Context) (*xtream.Account, error) {
	xc, ok := a.primary().(*xtream.Client)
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

// sourceIdentity identifies a source's catalog: changing server or account rebuilds it.
func sourceIdentity(s Settings) string {
	return "xtream|" + s.XtreamURL + "|" + s.XtreamUser
}

func notify(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// WakeSync requests an immediate sync.
func (a *App) WakeSync() { notify(a.wakeSync) }

// TestTMDB tries a key (empty: the saved one).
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

// guarded runs a background task and logs a panic instead of stopping the server: a panic on unexpected provider or
// TMDb data, repeated at each start (enrichment wakes at startup), crash-looped the container (audit of 3 December 2026).
func guarded(name string, fn func()) {
	defer func() {
		if v := recover(); v != nil {
			slog.Error("background task stopped by a panic", "task", name, "panic", v, "stack", string(debug.Stack()))
		}
	}()
	fn()
}

// Run syncs at a regular interval (earlier retry after a failure) and refreshes trending every day.
// At startup, the sync is not rerun if the last successful one is less than one interval old:
// a mere container restart no longer rereads the provider's whole catalog.
func (a *App) Run(ctx context.Context) {
	go guarded("trending", func() { a.trendingLoop(ctx) })
	go guarded("enrichment", func() { a.enrichLoop(ctx) })
	// Catalog qualities (badges, filter): recomputed at startup, then after each sync.
	go guarded("qualities", func() {
		if err := a.st.RefreshQuality(ctx, 0, catalog.StreamQuality); err != nil {
			slog.Warn("qualities not recomputed", "err", err)
		}
	})
	retry := time.Minute
	startup := true
	for {
		wait := a.Settings().SyncInterval
		skip := false
		if startup {
			startup = false
			if last := a.lastSync(ctx); !last.IsZero() && time.Since(last) < wait {
				skip, wait = true, wait-time.Since(last)
				slog.Info("startup sync not needed", "last", last.Format(time.DateTime), "next in", wait.Round(time.Minute))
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
					slog.Warn("sync: date not saved", "err", err)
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

// lastSync returns the date of the last successful sync (zero if unknown).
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
				slog.Warn("tmdb: trending", "err", err)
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

// enrichLoop completes TMDb details in the background: at startup, after each sync, when the key changes, and
// once an hour to catch up on network failures. Visible titles go first (store.PendingEnrich).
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
			// Age ratings of details enriched before they were supported (kids profiles, ticket #22).
			tm.RefreshCerts(ctx, a.st)
			a.enriching.Store(false)
		}
	}
}

// EnrichStatus: TMDb enrichment state for the administration.
type EnrichStatus struct {
	Running bool `json:"running"`
	Total   int  `json:"total"`   // titles with a TMDb ID
	Pending int  `json:"pending"` // titles still to enrich
}

func (a *App) EnrichStatus(ctx context.Context) EnrichStatus {
	// The counts scan the whole catalog (a quarter of a second on the NAS): kept a few seconds, the home page
	// uses them on every display.
	a.enrichMu.Lock()
	defer a.enrichMu.Unlock()
	if time.Since(a.enrichAt) > 15*time.Second {
		if total, pending, err := a.st.EnrichCounts(ctx); err == nil {
			a.enrichTotal, a.enrichPending, a.enrichAt = total, pending, time.Now()
		}
	}
	return EnrichStatus{Running: a.enriching.Load(), Total: a.enrichTotal, Pending: a.enrichPending}
}

// Reload rereads the configuration from the database (after a restore) and restarts sync and background tasks.
func (a *App) Reload(ctx context.Context) error {
	m, err := a.st.Settings(ctx)
	if err != nil {
		return err
	}
	a.apply(fromMap(m))
	a.WakeSync()
	notify(a.wakeTrend)
	notify(a.wakeTMDB)
	return nil
}
