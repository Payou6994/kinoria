package app

import (
	"context"
	"sort"
	"sync"
	"time"

	"strconv"

	"kinoria/internal/catalog"
	"kinoria/internal/m3u"
	"kinoria/internal/source"
	"kinoria/internal/store"
	"kinoria/internal/xtream"
)

// Plusieurs fournisseurs (ticket #28). La source n° 1 est le compte des réglages du serveur ; les sources
// supplémentaires (n° 2, 3…) sont dans store.ExtraSource. Les clés de flux portent leur source (store.EncodeKey).

// extraState : sources supplémentaires chargées et leurs clients.
type extraState struct {
	list    []store.ExtraSource
	clients map[int64]source.Source
}

// ReloadSources relit les sources supplémentaires et recrée leurs clients (après une modification).
func (a *App) ReloadSources(ctx context.Context) error {
	list, err := a.st.ExtraSources(ctx)
	if err != nil {
		return err
	}
	clients := map[int64]source.Source{}
	for _, x := range list {
		if !x.Enabled {
			continue
		}
		if c := newSourceClient(x); c != nil {
			clients[x.ID] = c
		}
	}
	a.mu.Lock()
	a.extra = extraState{list: list, clients: clients}
	a.mu.Unlock()
	a.accs.reset()
	return nil
}

// newSourceClient crée le client d'une source supplémentaire (nil : sorte inconnue).
func newSourceClient(x store.ExtraSource) source.Source {
	switch x.Kind {
	case "xtream":
		return xtream.New(xtream.Config{URL: x.URL, Username: x.Username, Password: x.Password, UserAgent: x.UserAgent})
	case "m3u":
		return m3u.New(x.URL, x.UserAgent)
	}
	return nil
}

// TestM3U lit une liste M3U et rend son nombre d'entrées (essai avant enregistrement).
func (a *App) TestM3U(ctx context.Context, url, userAgent string) (int, error) {
	return m3u.New(url, userAgent).Count(ctx)
}

// SetSourceOrder enregistre l'ordre de préférence des sources (n° dans l'ordre voulu).
func (a *App) SetSourceOrder(ctx context.Context, ids []int64) error {
	for pos, id := range ids {
		if id == 1 {
			if err := a.st.SaveSettings(ctx, map[string]string{kPrimaryPos: strconv.Itoa(pos)}); err != nil {
				return err
			}
			a.mu.Lock()
			a.settings.PrimaryPosition = pos
			a.mu.Unlock()
			continue
		}
		x, err := a.st.ExtraSource(ctx, id)
		if err != nil || x == nil {
			return err
		}
		x.Position = pos
		if _, err := a.st.SaveExtraSource(ctx, *x); err != nil {
			return err
		}
	}
	return a.ReloadSources(ctx)
}

// ExtraSources renvoie les sources supplémentaires (mots de passe compris : à ne jamais renvoyer à l'interface).
func (a *App) ExtraSources() []store.ExtraSource {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return append([]store.ExtraSource(nil), a.extra.list...)
}

// Sources renvoie les sources en service, dans l'ordre de préférence : position (la source n° 1 a celle des réglages),
// puis numéro.
func (a *App) Sources() []catalog.Entry {
	a.mu.RLock()
	defer a.mu.RUnlock()
	type ranked struct {
		e   catalog.Entry
		pos int
	}
	var rs []ranked
	if a.src != nil {
		rs = append(rs, ranked{catalog.Entry{ID: 1, Src: a.src}, a.settings.PrimaryPosition})
	}
	for _, x := range a.extra.list {
		if c := a.extra.clients[x.ID]; c != nil {
			rs = append(rs, ranked{catalog.Entry{ID: x.ID, Src: c}, x.Position})
		}
	}
	sort.SliceStable(rs, func(i, j int) bool {
		if rs[i].pos != rs[j].pos {
			return rs[i].pos < rs[j].pos
		}
		return rs[i].e.ID < rs[j].e.ID
	})
	out := make([]catalog.Entry, len(rs))
	for i, r := range rs {
		out[i] = r.e
	}
	return out
}

// SourceByID renvoie le client d'une source (nil : inconnue ou hors service).
func (a *App) SourceByID(sid int64) source.Source {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if sid == 1 {
		return a.src
	}
	return a.extra.clients[sid]
}

// SourceFor renvoie la source d'une clé de flux et l'identifiant du flux chez elle.
func (a *App) SourceFor(key int64) (source.Source, int64) {
	sid, k := store.DecodeKey(key)
	return a.SourceByID(sid), k
}

// SourceRank : rang de préférence d'une source (0 : la première ; grand nombre : inconnue).
func (a *App) SourceRank(sid int64) int {
	for i, e := range a.Sources() {
		if e.ID == sid {
			return i
		}
	}
	return 1 << 20
}

// accounts : état du compte de chaque source Xtream, gardé une minute.
type accounts struct {
	mu sync.Mutex
	m  map[int64]accountEntry
}

type accountEntry struct {
	at  time.Time
	acc xtream.Account
	err error
}

func (c *accounts) reset() {
	c.mu.Lock()
	c.m = nil
	c.mu.Unlock()
}

// AccountFor renvoie l'état du compte d'une source Xtream (nil si ce n'en est pas une), gardé une minute ; fresh :
// sans cache (vérification avant une lecture).
func (a *App) AccountFor(ctx context.Context, sid int64, fresh bool) (*xtream.Account, error) {
	if sid == 1 {
		if fresh {
			return a.FreshAccount(ctx)
		}
		return a.Account(ctx)
	}
	xc, ok := a.SourceByID(sid).(*xtream.Client)
	if !ok || xc == nil {
		return nil, nil
	}
	a.accs.mu.Lock()
	e, cached := a.accs.m[sid]
	a.accs.mu.Unlock()
	if cached && !fresh && time.Since(e.at) < time.Minute {
		if e.err != nil {
			return nil, e.err
		}
		acc := e.acc
		return &acc, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	acc, err := xc.Account(ctx)
	a.accs.mu.Lock()
	if a.accs.m == nil {
		a.accs.m = map[int64]accountEntry{}
	}
	a.accs.m[sid] = accountEntry{time.Now(), acc, err}
	a.accs.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return &acc, nil
}

// StreamLimitFor : lectures simultanées permises chez une source (0 : pas de limite imposée par Kinoria). Source
// n° 1 : réglage du serveur, sinon le compte ; autres : leur réglage, sinon leur compte Xtream, sinon une.
func (a *App) StreamLimitFor(ctx context.Context, sid int64) int {
	if sid == 1 {
		return a.StreamLimit(ctx)
	}
	for _, x := range a.ExtraSources() {
		if x.ID != sid {
			continue
		}
		if x.MaxStreams > 0 {
			return x.MaxStreams
		}
		if acc, err := a.AccountFor(ctx, sid, false); err == nil && acc != nil {
			return acc.MaxConnections
		}
		return 1
	}
	return 0
}
