package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"kinoria/internal/play"
	"kinoria/internal/source"
	"kinoria/internal/store"
)

// TV en direct (phase 3) : liste des chaînes par catégorie, logos relayés et favoris par profil.
// Ni l'adresse des logos ni rien qui désigne le fournisseur ne part au navigateur : seul l'identifiant de la chaîne.

type channelView struct {
	ID      int64     `json:"id"`
	Num     int       `json:"num,omitempty"`
	Name    string    `json:"name"`
	Logo    bool      `json:"logo,omitempty"` // logo disponible : /api/live/{id}/logo
	Archive bool      `json:"archive,omitempty"`
	Now     *slotView `json:"now,omitempty"`  // émission en cours (guide des programmes)
	Next    *slotView `json:"next,omitempty"` // émission suivante
}

// slotView est une émission du guide, sans son résumé (liste des chaînes : réponse légère).
type slotView struct {
	Title string `json:"title"`
	Start int64  `json:"start"` // secondes Unix
	Stop  int64  `json:"stop"`
}

func slot(p *store.Programme) *slotView {
	if p == nil {
		return nil
	}
	return &slotView{Title: p.Title, Start: p.Start.Unix(), Stop: p.Stop.Unix()}
}

// nowNext sépare l'émission en cours de la suivante (la première peut déjà être « ensuite » s'il y a un trou).
func nowNext(progs []store.Programme, at time.Time) (now, next *store.Programme) {
	for i := range progs {
		p := &progs[i]
		if !p.Start.After(at) && p.Stop.After(at) {
			now = p
		} else if p.Start.After(at) && next == nil {
			next = p
		}
	}
	return now, next
}

type channelGroup struct {
	Name     string        `json:"name"`
	Channels []channelView `json:"channels"`
}

// live : GET /api/live — chaînes regroupées par catégorie du fournisseur, dans l'ordre du fournisseur.
func (s *Server) live(w http.ResponseWriter, r *http.Request) {
	chs, err := s.st.Channels(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	at := time.Now()
	guide, err := s.st.NowNext(r.Context(), at)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.viewer(r)
	groups := []channelGroup{}
	index := map[string]int{}
	for _, c := range chs {
		if !v.allowsChannel(c) {
			continue
		}
		i, ok := index[c.Category]
		if !ok {
			i = len(groups)
			index[c.Category] = i
			groups = append(groups, channelGroup{Name: c.Category, Channels: []channelView{}})
		}
		v := channelView{ID: c.Key, Num: c.Num, Name: c.Name, Logo: c.Logo != "", Archive: c.Archive}
		now, next := nowNext(guide[store.GuideKey(c)], at)
		v.Now, v.Next = slot(now), slot(next)
		groups[i].Channels = append(groups[i].Channels, v)
	}
	writeJSON(w, map[string]any{"categories": groups})
}

// channelGuide : GET /api/live/{id}/guide — émission en cours et suivante d'une chaîne, avec leur résumé.
func (s *Server) channelGuide(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	c, found, err := s.st.Channel(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	if !found || !s.viewer(r).allowsChannel(c) {
		http.NotFound(w, r)
		return
	}
	out := map[string]any{}
	at := time.Now()
	progs, err := s.st.ChannelNowNext(r.Context(), store.GuideKey(c), at)
	if err != nil {
		fail(w, err)
		return
	}
	now, next := nowNext(progs, at)
	if now != nil {
		out["now"] = now
	}
	if next != nil {
		out["next"] = next
	}
	writeJSON(w, out)
}

// channelLogo : GET /api/live/{id}/logo — logo de la chaîne, relayé depuis la source et gardé un jour par le navigateur.
func (s *Server) channelLogo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	c, found, err := s.st.Channel(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	src := s.app.Source()
	if !found || c.Logo == "" || src == nil || !s.viewer(r).allowsChannel(c) {
		http.NotFound(w, r)
		return
	}
	s.relayImage(w, r, src, c.Logo)
}

// relayImage sert une image du fournisseur ou d'un site tiers (logo de chaîne, affiche) sans en donner l'adresse au
// navigateur : gardée en mémoire, refusée si ce n'est pas une image ou si elle est trop lourde.
func (s *Server) relayImage(w http.ResponseWriter, r *http.Request, src source.Source, u string) {
	if e, ok := s.logos.get(u); ok {
		if e.data == nil {
			http.Error(w, "image indisponible", http.StatusBadGateway)
			return
		}
		imageHeaders(w, e.ct)
		_, _ = w.Write(e.data)
		return
	}
	resp, err := src.Image(r.Context(), u)
	if err != nil {
		if r.Context().Err() == nil {
			s.logos.put(u, logoEntry{}) // échec gardé un moment : pas de nouvel essai à chaque affichage
		}
		http.Error(w, "image indisponible", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	ct := resp.Header.Get("Content-Type")
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxLogo+1))
	if err != nil || resp.StatusCode != http.StatusOK || !strings.HasPrefix(ct, "image/") || len(data) > maxLogo {
		s.logos.put(u, logoEntry{})
		http.Error(w, "image indisponible", http.StatusBadGateway)
		return
	}
	s.logos.put(u, logoEntry{ct: ct, data: data})
	imageHeaders(w, ct)
	_, _ = w.Write(data)
}

// poster : GET /api/titles/{id}/poster — affiche du fournisseur relayée (tant que TMDb ne l'a pas remplacée).
func (s *Server) poster(w http.ResponseWriter, r *http.Request) {
	t := s.getTitle(w, r)
	if t == nil {
		return
	}
	src := s.app.Source()
	if t.ProviderPoster == "" || src == nil {
		http.NotFound(w, r)
		return
	}
	s.relayImage(w, r, src, t.ProviderPoster)
}

// Logos des chaînes gardés en mémoire : ils viennent de sites tiers, et chaque appareil en demande des centaines.
const (
	maxLogo      = 512 << 10 // logo plus lourd : refusé
	logoCacheMax = 32 << 20  // mémoire totale des logos gardés
	logoTTL      = 24 * time.Hour
	logoFailTTL  = time.Hour
)

type logoEntry struct {
	ct   string
	data []byte // nil : échec
	at   time.Time
}

type logoCache struct {
	mu   sync.Mutex
	m    map[string]logoEntry
	size int
}

func (c *logoCache) get(url string) (logoEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[url]
	if !ok {
		return e, false
	}
	ttl := logoTTL
	if e.data == nil {
		ttl = logoFailTTL
	}
	if time.Since(e.at) > ttl {
		c.size -= len(e.data)
		delete(c.m, url)
		return e, false
	}
	return e, true
}

func (c *logoCache) put(url string, e logoEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]logoEntry{}
	}
	if c.size+len(e.data) > logoCacheMax {
		// Plein : on repart de zéro (les logos reviennent vite, et la mémoire reste bornée sans comptabilité fine).
		c.m, c.size = map[string]logoEntry{}, 0
	}
	if old, ok := c.m[url]; ok {
		c.size -= len(old.data)
	}
	e.at = time.Now()
	c.m[url] = e
	c.size += len(e.data)
}

// imageHeaders prépare la réponse d'une image relayée depuis la source. L'image vient d'un tiers : une SVG pourrait
// contenir du script, exécuté sur l'adresse de Kinoria si on l'ouvrait directement. La politique de sécurité l'interdit.
func imageHeaders(w http.ResponseWriter, contentType string) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
}

// channelFavorites : GET /api/profiles/{pid}/channels/favorites — identifiants des chaînes favorites du profil.
func (s *Server) channelFavorites(w http.ResponseWriter, r *http.Request) {
	pid, ok := s.ownedProfile(w, r)
	if !ok {
		return
	}
	ids, err := s.st.ChannelFavorites(r.Context(), pid)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, ids)
}

// setChannelFavorite : PUT / DELETE /api/profiles/{pid}/channels/favorites/{id}.
func (s *Server) setChannelFavorite(fav bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pid, ok := s.ownedProfile(w, r)
		if !ok {
			return
		}
		id, ok := pathID(r, "id")
		if !ok {
			http.Error(w, "id invalide", http.StatusBadRequest)
			return
		}
		found, err := s.st.SetChannelFavorite(r.Context(), pid, id, fav)
		if err != nil {
			fail(w, err)
			return
		}
		if !found {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// liveStream : GET /api/live/{id}/stream — flux d'une chaîne converti pour le navigateur.
// Une chaîne regardée par plusieurs spectateurs n'utilise qu'une connexion chez le fournisseur (play.Hub) : seule son
// ouverture réserve une connexion, libérée quand le dernier spectateur part.
func (s *Server) liveStream(w http.ResponseWriter, r *http.Request) {
	w = &sentWriter{ResponseWriter: w, admin: isAdmin(r)}
	id, ok := pathID(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	c, found, err := s.st.Channel(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	if !found || !s.viewer(r).allowsChannel(c) {
		http.NotFound(w, r)
		return
	}
	src := s.app.Source()
	if src == nil {
		http.Error(w, "aucune source n'est configurée", http.StatusServiceUnavailable)
		return
	}
	if _, ok := src.(source.Live); !ok {
		http.Error(w, "cette source ne propose pas la TV en direct", http.StatusNotImplemented)
		return
	}
	r, done, ok := s.track(w, r, fmt.Sprintf("%d:live:%d", userID(r), c.Key), "la chaîne "+c.Name,
		store.HistoryEntry{Kind: "live", TitleID: c.Key, Name: c.Name})
	if !ok {
		return
	}
	defer done()
	// Versions de la chaîne (même identifiant de guide) : celles de la même source servent de secours sous la même
	// connexion (FHD → HD → SD) ; celles d'autres sources prennent le relais quand cette source n'a plus de connexion
	// libre (plusieurs fournisseurs, ticket #28).
	var others []store.Channel
	if vs, err := s.st.ChannelVersions(r.Context(), c); err == nil {
		viewer := s.viewer(r)
		for _, v := range vs {
			if viewer.allowsChannel(v) {
				others = append(others, v)
			}
		}
	}
	tried := map[int64]bool{}
	for {
		sid, _ := store.DecodeKey(c.Key)
		tried[sid] = true
		candidates := []store.Channel{c}
		var elsewhere []store.Channel
		for _, v := range others {
			if vs, _ := store.DecodeKey(v.Key); vs == sid {
				candidates = append(candidates, v)
			} else if !tried[vs] {
				elsewhere = append(elsewhere, v)
			}
		}
		slices.SortStableFunc(candidates[1:], func(a, b store.Channel) int { return qualityRank(a.Name) - qualityRank(b.Name) })
		ch := c
		open := func() (io.ReadCloser, func(), error) {
			release, err := s.liveLease(r, ch.Key, "la chaîne "+ch.Name)
			if err != nil {
				return nil, nil, err
			}
			// La connexion vit avec la diffusion, pas avec la requête de celui qui l'a ouverte. Coupée ou bloquée par
			// le fournisseur, la chaîne est rouverte sous la même réservation (play.Resilient : jamais deux connexions).
			body, err := play.NewResilient(ch.Name, versionOpener(src, candidates))
			if err != nil {
				release()
				return nil, nil, err
			}
			return body, release, nil
		}
		if r.URL.Query().Get("direct") == "1" {
			// Lecteur natif (Kinoria TV) : la chaîne d'origine, sans conversion (son 5.1, désentrelacement par la TV).
			err = s.play.ServeLiveDirect(w, r, strconv.FormatInt(ch.Key, 10), open)
		} else {
			err = s.play.ServeLive(w, r, strconv.FormatInt(ch.Key, 10), open)
		}
		var refused errLiveRefused
		busy := errors.As(err, &refused) || errors.Is(err, source.ErrBusy)
		if busy && !started(w) && len(elsewhere) > 0 {
			// Même chaîne chez une autre source, la mieux placée dans l'ordre de préférence.
			slices.SortStableFunc(elsewhere, func(a, b store.Channel) int {
				sa, _ := store.DecodeKey(a.Key)
				sb, _ := store.DecodeKey(b.Key)
				if d := s.app.SourceRank(sa) - s.app.SourceRank(sb); d != 0 {
					return d
				}
				return qualityRank(a.Name) - qualityRank(b.Name)
			})
			slog.Info("direct : source occupée, autre source", "chaîne", c.Name, "version", elsewhere[0].Name)
			c = elsewhere[0]
			continue
		}
		switch {
		case errors.As(err, &refused):
			http.Error(w, refused.msg, http.StatusConflict)
		case err != nil:
			playError(w, err)
		}
		return
	}
}

// scheduleHours : durée maximale d'une grille demandée d'un coup.
const scheduleHours = 6

type scheduleRow struct {
	channelView
	Programmes []store.Programme `json:"programmes"`
}

// schedule : GET /api/live/schedule?cat=…&from=…&hours=… — grille des programmes des chaînes d'une catégorie (de toutes
// les chaînes : ?all=1 ; des favoris du profil : ?fav=<pid>) entre from (secondes Unix, défaut : maintenant) et
// from + hours.
func (s *Server) schedule(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from := time.Now()
	if v, err := strconv.ParseInt(q.Get("from"), 10, 64); err == nil && v > 0 {
		from = time.Unix(v, 0)
	}
	hours, err := strconv.Atoi(q.Get("hours"))
	if err != nil || hours <= 0 || hours > scheduleHours {
		hours = 3
	}
	to := from.Add(time.Duration(hours) * time.Hour)
	chs, err := s.st.Channels(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	v := s.viewer(r)
	allowed := chs[:0:0]
	for _, c := range chs {
		if v.allowsChannel(c) {
			allowed = append(allowed, c)
		}
	}
	chs = allowed
	var pick []store.Channel
	if q.Get("all") == "1" {
		pick = chs // déjà dans l'ordre des numéros du fournisseur
	} else if fav := q.Get("fav"); fav != "" {
		r.SetPathValue("pid", fav)
		pid, ok := s.ownedProfile(w, r)
		if !ok {
			return
		}
		ids, err := s.st.ChannelFavorites(r.Context(), pid)
		if err != nil {
			fail(w, err)
			return
		}
		byKey := make(map[int64]store.Channel, len(chs))
		for _, c := range chs {
			byKey[c.Key] = c
		}
		for _, id := range ids {
			if c, ok := byKey[id]; ok {
				pick = append(pick, c)
			}
		}
	} else {
		cat := q.Get("cat")
		for _, c := range chs {
			if c.Category == cat {
				pick = append(pick, c)
			}
		}
	}
	keys := make([]string, len(pick))
	for i, c := range pick {
		keys[i] = store.GuideKey(c)
	}
	progs, err := s.st.Schedule(r.Context(), keys, from, to)
	if err != nil {
		fail(w, err)
		return
	}
	rows := make([]scheduleRow, 0, len(pick))
	for i, c := range pick {
		p := progs[keys[i]]
		if p == nil {
			p = []store.Programme{}
		}
		rows = append(rows, scheduleRow{channelView: channelView{ID: c.Key, Num: c.Num, Name: c.Name, Logo: c.Logo != ""}, Programmes: p})
	}
	writeJSON(w, map[string]any{"from": from.Unix(), "to": to.Unix(), "channels": rows})
}

// qualityRank : ordre de préférence des versions de secours d'une chaîne, d'après son nom.
func qualityRank(name string) int {
	n := " " + strings.ToUpper(name) + " "
	switch {
	case strings.Contains(n, " FHD ") || strings.Contains(n, " 1080"):
		return 0
	case strings.Contains(n, " HD "):
		return 1
	case strings.Contains(n, " SD "):
		return 2
	}
	return 3
}

// versionOpener ouvre la chaîne, ou à défaut une de ses autres versions (bascule), une à la fois : une connexion au
// plus. La version qui répond est gardée pour les reprises suivantes. Un refus « connexions occupées » n'est pas une
// panne de la chaîne : il est rendu tel quel, sans essayer les autres.
func versionOpener(src source.Source, candidates []store.Channel) func(ctx context.Context) (io.ReadCloser, error) {
	streams := make([]source.Stream, len(candidates))
	for i, c := range candidates {
		streams[i] = src.Stream(source.Ref{Kind: "live", ID: strconv.FormatInt(c.Key, 10), Container: "ts"})
	}
	current := 0
	return func(ctx context.Context) (io.ReadCloser, error) {
		var first error
		for k := range streams {
			i := (current + k) % len(streams)
			resp, err := streams[i].Open(ctx, "")
			if err == nil {
				if i != current {
					slog.Warn("direct : bascule vers une autre version", "chaîne", candidates[current].Name, "version", candidates[i].Name)
					play.RecordRelay(play.RelayEvent{Kind: play.EventFallback, Name: candidates[current].Name, Other: candidates[i].Name})
					current = i
				}
				return resp.Body, nil
			}
			if first == nil {
				first = err
			}
			if errors.Is(err, source.ErrBusy) || ctx.Err() != nil {
				return nil, err
			}
		}
		return nil, first
	}
}
