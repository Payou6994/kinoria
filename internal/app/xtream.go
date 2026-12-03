package app

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"kinoria/internal/xtream"
)

// accountCache keeps the Xtream account state for one minute: used by the administration and the playback limit.
type accountCache struct {
	mu  sync.Mutex
	at  time.Time
	key string
	acc xtream.Account
	err error
	// lastMax: the account's connection limit at its last successful reading, kept while the account API is down.
	lastMax int
}

// Account returns the account state when the source is Xtream (nil otherwise).
func (a *App) Account(ctx context.Context) (*xtream.Account, error) {
	xc, ok := a.primary().(*xtream.Client)
	if !ok || xc == nil {
		return nil, nil
	}
	key := sourceIdentity(a.Settings())
	a.acc.mu.Lock()
	defer a.acc.mu.Unlock()
	if a.acc.key == key && time.Since(a.acc.at) < time.Minute {
		if a.acc.err != nil {
			return nil, a.acc.err
		}
		acc := a.acc.acc
		return &acc, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	acc, err := xc.Account(ctx)
	a.acc.at, a.acc.key, a.acc.acc, a.acc.err = time.Now(), key, acc, err
	if err != nil {
		return nil, err
	}
	if acc.MaxConnections > 0 {
		a.acc.lastMax = acc.MaxConnections
	}
	return &acc, nil
}

// StreamLimit returns the maximum number of simultaneous playbacks (0: no limit imposed by Kinoria).
// Explicit setting, otherwise the Xtream account's limit.
func (a *App) StreamLimit(ctx context.Context) int {
	if n := a.Settings().MaxStreams; n > 0 {
		return n
	}
	acc, err := a.Account(ctx)
	if err == nil {
		if acc != nil {
			return acc.MaxConnections
		}
		return 0 // not an Xtream source: no limit known
	}
	// Account API down while streams may still work: the last known limit, otherwise one connection. Before the
	// audit of 3 December 2026 there was no limit at all, and a second viewer opened a second provider connection.
	a.acc.mu.Lock()
	defer a.acc.mu.Unlock()
	if a.acc.lastMax > 0 {
		return a.acc.lastMax
	}
	return 1
}

// ErrPasswordForOtherHost: the saved password is only reused for the same server.
var ErrPasswordForOtherHost = errors.New("autre serveur : saisissez le mot de passe du compte")

// SameXtreamHost reports whether two addresses designate the same Xtream server (host and port).
func SameXtreamHost(a, b string) bool {
	ua, err1 := url.Parse(strings.TrimSpace(a))
	ub, err2 := url.Parse(strings.TrimSpace(b))
	return err1 == nil && err2 == nil && ua.Host != "" && strings.EqualFold(ua.Host, ub.Host)
}

// storedPassword reuses the saved password when none is entered, but only for the saved
// server: it must never go to another address.
func (a *App) storedPassword(baseURL, password string) (string, error) {
	if password != "" {
		return password, nil
	}
	cur := a.Settings()
	if cur.XtreamPassword == "" {
		return "", nil
	}
	if !SameXtreamHost(baseURL, cur.XtreamURL) {
		return "", ErrPasswordForOtherHost
	}
	return cur.XtreamPassword, nil
}

// TestXtream tries an Xtream account (empty password: the saved one, for the same server).
func (a *App) TestXtream(ctx context.Context, baseURL, user, password, userAgent string) (xtream.Account, error) {
	password, err := a.storedPassword(baseURL, password)
	if err != nil {
		return xtream.Account{}, err
	}
	s := Settings{XtreamURL: baseURL, SyncInterval: time.Hour, VersionRules: "x=x"}
	if err := s.Validate(); err != nil {
		return xtream.Account{}, err
	}
	if s.XtreamURL == "" || strings.TrimSpace(user) == "" || password == "" {
		return xtream.Account{}, errors.New("adresse, utilisateur et mot de passe requis")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return xtream.New(xtream.Config{URL: s.XtreamURL, Username: strings.TrimSpace(user), Password: password, UserAgent: userAgent}).Account(ctx)
}

// Categories lists the movie and series categories of the Xtream source, sorted by name.
func (a *App) Categories(ctx context.Context) (movies, series, live []string, err error) {
	xc, ok := a.primary().(*xtream.Client)
	if !ok || xc == nil {
		return nil, nil, nil, errors.New("les catégories se choisissent avec une source Xtream")
	}
	return categoriesOf(ctx, xc)
}

// CategoriesFor reads the categories of an Xtream account not yet saved (first-run wizard);
// an empty password reuses the saved one.
func (a *App) CategoriesFor(ctx context.Context, baseURL, user, password, userAgent string) (movies, series, live []string, err error) {
	if password, err = a.storedPassword(baseURL, password); err != nil {
		return nil, nil, nil, err
	}
	s := Settings{XtreamURL: baseURL, SyncInterval: time.Hour, VersionRules: "x=x"}
	if err := s.Validate(); err != nil {
		return nil, nil, nil, err
	}
	if s.XtreamURL == "" || strings.TrimSpace(user) == "" || password == "" {
		return nil, nil, nil, errors.New("adresse, utilisateur et mot de passe requis")
	}
	return categoriesOf(ctx, xtream.New(xtream.Config{URL: s.XtreamURL, Username: strings.TrimSpace(user), Password: password, UserAgent: userAgent}))
}

func categoriesOf(ctx context.Context, xc *xtream.Client) (movies, series, live []string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	vc, err := xc.VODCategories(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	sc, err := xc.SeriesCategories(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	// Live-TV-less account: no channel categories, without it being an error.
	lc, _ := xc.LiveCategories(ctx)
	return names(vc), names(sc), names(lc), nil
}

func names(cats []xtream.Category) []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range cats {
		if c.Name != "" && !seen[c.Name] {
			seen[c.Name] = true
			out = append(out, c.Name)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out
}
