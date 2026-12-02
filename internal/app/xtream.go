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

// accountCache garde l'état du compte Xtream une minute : il sert à l'administration et à la limite de lectures.
type accountCache struct {
	mu  sync.Mutex
	at  time.Time
	key string
	acc xtream.Account
	err error
}

// Account renvoie l'état du compte quand la source est Xtream (nil sinon).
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
	return &acc, nil
}

// StreamLimit renvoie le nombre maximal de lectures simultanées (0 : pas de limite imposée par Kinoria).
// Réglage explicite, sinon limite du compte Xtream.
func (a *App) StreamLimit(ctx context.Context) int {
	if n := a.Settings().MaxStreams; n > 0 {
		return n
	}
	if acc, err := a.Account(ctx); err == nil && acc != nil {
		return acc.MaxConnections
	}
	return 0
}

// ErrPasswordForOtherHost : le mot de passe enregistré n'est réutilisé que pour le même serveur.
var ErrPasswordForOtherHost = errors.New("autre serveur : saisissez le mot de passe du compte")

// SameXtreamHost indique si deux adresses désignent le même serveur Xtream (hôte et port).
func SameXtreamHost(a, b string) bool {
	ua, err1 := url.Parse(strings.TrimSpace(a))
	ub, err2 := url.Parse(strings.TrimSpace(b))
	return err1 == nil && err2 == nil && ua.Host != "" && strings.EqualFold(ua.Host, ub.Host)
}

// storedPassword reprend le mot de passe enregistré quand aucun n'est saisi, mais seulement pour le serveur
// enregistré : il ne doit jamais partir vers une autre adresse.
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

// TestXtream essaie un compte Xtream (mot de passe vide : celui enregistré, pour le même serveur).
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

// Categories liste les catégories de films et de séries de la source Xtream, triées par nom.
func (a *App) Categories(ctx context.Context) (movies, series, live []string, err error) {
	xc, ok := a.primary().(*xtream.Client)
	if !ok || xc == nil {
		return nil, nil, nil, errors.New("les catégories se choisissent avec une source Xtream")
	}
	return categoriesOf(ctx, xc)
}

// CategoriesFor lit les catégories d'un compte Xtream pas encore enregistré (assistant de premier démarrage) ;
// un mot de passe vide reprend celui enregistré.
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
	// Compte sans TV en direct : pas de catégories de chaînes, sans que ce soit une erreur.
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
