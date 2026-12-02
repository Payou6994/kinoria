package catalog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"kinoria/internal/source"
	"kinoria/internal/store"
	"kinoria/internal/xmltv"
)

// Options règle ce que la synchro importe.
type Options struct {
	ExcludeGenres     []string // en minuscules
	ExcludeCategories []string // noms de catégorie du fournisseur (sources regroupées par Kinoria)
	GuideURL          string   // guide XMLTV externe ; vide : celui de la source
}

// Entry : une source configurée (n° 1, 2…, voir store.EncodeKey), dans l'ordre de préférence.
type Entry struct {
	ID  int64
	Src source.Source
}

// Source fournit les sources configurées (aucune : pas configuré), dans l'ordre de préférence, et les options de
// synchro.
type Source func() ([]Entry, Options)

type Syncer struct {
	source Source
	st     *store.Store
	enrich func(context.Context)

	mu      sync.Mutex
	running bool
	last    Status
}

type Status struct {
	Running    bool      `json:"running"`
	Phase      string    `json:"phase,omitempty"`
	Started    time.Time `json:"started,omitempty"`
	Finished   time.Time `json:"finished,omitempty"`
	Movies     int       `json:"movies"`
	Series     int       `json:"series"`
	Channels   int       `json:"channels"`
	Programmes int       `json:"programmes"`
	Excluded   int       `json:"excluded"`
	Error      string    `json:"error,omitempty"`
	Warnings   []string  `json:"warnings,omitempty"` // synchro terminée avec prudence (rien supprimé…)
}

func NewSyncer(st *store.Store, source Source) *Syncer {
	return &Syncer{st: st, source: source}
}

// OnSynced enregistre une étape lancée après chaque sync réussie (enrichissement TMDb).
func (s *Syncer) OnSynced(fn func(context.Context)) { s.enrich = fn }

func (s *Syncer) setPhase(p string) {
	s.mu.Lock()
	s.last.Phase = p
	s.mu.Unlock()
}

func (s *Syncer) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.last
	st.Running = s.running
	return st
}

// Run lance une sync complète ; renvoie false si une sync tourne déjà.
func (s *Syncer) Run(ctx context.Context) bool {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return false
	}
	s.running = true
	s.last = Status{Started: time.Now()}
	s.mu.Unlock()

	res := s.last
	err := s.run(ctx, &res)
	res.Finished = time.Now()
	if err != nil {
		res.Error = err.Error()
		slog.Error("sync", "err", err)
	} else {
		slog.Info("sync terminée", "films", res.Movies, "series", res.Series, "chaines", res.Channels, "exclus", res.Excluded, "durée", res.Finished.Sub(res.Started).Round(time.Second))
		if err := s.st.RefreshQuality(ctx, 0, StreamQuality); err != nil {
			slog.Warn("sync : qualités non recalculées", "err", err)
		}
	}
	s.mu.Lock()
	s.running, s.last = false, res
	s.mu.Unlock()
	return true
}

var ErrNotConfigured = errors.New("aucune source n'est configurée")

func (s *Syncer) run(ctx context.Context, res *Status) error {
	srcs, opts := s.source()
	if len(srcs) == 0 {
		return ErrNotConfigured
	}
	s.setPhase(srcs[0].Src.Kind())
	for _, kind := range []string{"movie", "series"} {
		start := time.Now()
		n, received, err := s.syncGroups(ctx, srcs, kind, opts, start, res)
		if err != nil {
			return err
		}
		// Purge par source : une source en panne ou qui ne renvoie rien garde ses titres, sans toucher aux autres.
		for _, e := range srcs {
			if received[e.ID] == 0 {
				// Avertissement seulement si cette source avait des titres de ce type (une liste M3U n'a pas de séries).
				lo, hi := store.KeyRange(e.ID)
				if had, _, err := s.st.StaleStreams(ctx, kind, lo, hi, start); err == nil && had > 0 {
					slog.Warn("sync : la source n'a renvoyé aucun titre, rien n'est supprimé", "source", e.ID, "type", kind)
					res.Warnings = append(res.Warnings, fmt.Sprintf("aucun titre reçu pour « %s » : catalogue conservé", kindLabel(kind)))
				}
				continue
			}
			if err := s.purge(ctx, kind, e.ID, start, res); err != nil {
				return err
			}
		}
		if kind == "movie" {
			res.Movies = n
		} else {
			res.Series = n
		}
	}
	s.setPhase("chaînes")
	for _, e := range srcs {
		live, ok := e.Src.(source.Live)
		if !ok {
			continue
		}
		// Une erreur sur les chaînes (compte sans TV en direct, panne) ne remet pas en cause les films et séries.
		if err := s.syncChannels(ctx, e.ID, live, opts, res); err != nil {
			if ctx.Err() != nil {
				return err
			}
			slog.Warn("sync : chaînes non mises à jour", "source", e.ID, "err", err)
			res.Warnings = append(res.Warnings, "chaînes non mises à jour : "+err.Error())
		}
	}
	if guide := guideSource(srcs[0].Src, opts); guide != nil {
		if err := s.syncGuide(ctx, guide, res); err != nil {
			if ctx.Err() != nil {
				return err
			}
			slog.Warn("sync : guide des programmes non mis à jour", "err", err)
			res.Warnings = append(res.Warnings, "guide des programmes non mis à jour : "+err.Error())
		}
	}
	if n, err := s.st.RelinkMyList(ctx); err != nil {
		slog.Warn("sync : rattachement de Ma liste", "err", err)
	} else if n > 0 {
		slog.Info("Ma liste rattachée au nouveau catalogue", "titres", n)
	}
	if n, err := s.st.RelinkProgress(ctx); err != nil {
		slog.Warn("sync : rattachement des positions de lecture", "err", err)
	} else if n > 0 {
		slog.Info("positions de lecture rattachées au nouveau catalogue", "lectures", n)
	}
	if err := s.st.Optimize(ctx); err != nil {
		slog.Warn("sync : statistiques de la base", "err", err)
	}
	if s.enrich != nil {
		s.enrich(ctx) // réveille l'enrichissement TMDb, qui tourne à part
	}
	return nil
}

// withoutCategories retire les publications des catégories exclues par l'administrateur.
func withoutCategories(items []source.Item, exclude []string, excluded *int) []source.Item {
	if len(exclude) == 0 {
		return items
	}
	skip := make(map[string]bool, len(exclude))
	for _, c := range exclude {
		skip[strings.TrimSpace(c)] = true
	}
	out := items[:0:0]
	for _, it := range items {
		if skip[strings.TrimSpace(it.Category)] {
			*excluded++
			continue
		}
		out = append(out, it)
	}
	return out
}

func kindLabel(kind string) string {
	if kind == "series" {
		return "séries"
	}
	return "films"
}

// maxPurgeShare : au-delà de cette part du catalogue à supprimer d'un coup, on suspecte une panne du fournisseur
// (catégories manquantes, réponse partielle) et on ne supprime rien.
const maxPurgeShare = 0.2

// purge retire les publications d'une source disparues chez elle, puis les titres qui n'en ont plus aucune.
func (s *Syncer) purge(ctx context.Context, kind string, sid int64, start time.Time, res *Status) error {
	lo, hi := store.KeyRange(sid)
	total, stale, err := s.st.StaleStreams(ctx, kind, lo, hi, start)
	if err != nil {
		return err
	}
	if total >= 100 && float64(stale) > maxPurgeShare*float64(total) {
		slog.Warn("sync : trop de titres disparus d'un coup, suppression suspendue", "source", sid, "type", kind, "disparus", stale, "total", total)
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d %s sur %d ont disparu chez le fournisseur : suppression suspendue par prudence",
			stale, kindLabel(kind), total))
		return nil
	}
	purged, err := s.st.PurgeSourceStreams(ctx, kind, lo, hi, start)
	if err != nil {
		return fmt.Errorf("purge %s: %w", kind, err)
	}
	if purged > 0 {
		slog.Info("titres retirés", "source", sid, "type", kind, "nb", purged)
	}
	return nil
}

// syncGroups : chaque entrée est une publication ; Kinoria regroupe celles d'un même titre.
// Renvoie le nombre de titres.
//
// Toutes les sources sont lues puis regroupées ensemble (un même film chez deux sources : un titre, deux publications) ;
// leurs clés portent la source (store.EncodeKey). received : publications reçues par source (0 : panne ou liste vide,
// rien ne sera purgé pour elle). Une source en erreur n'arrête pas les autres, sauf si c'est la seule.
func (s *Syncer) syncGroups(ctx context.Context, srcs []Entry, kind string, opts Options, start time.Time, res *Status) (int, map[int64]int, error) {
	var items []source.Item
	received := map[int64]int{}
	for _, e := range srcs {
		before := len(items)
		err := e.Src.Each(ctx, kind, func(batch []source.Item, total int) error {
			if len(items) == before {
				slog.Info("sync en cours", "source", e.ID, "type", kind, "publications", total)
			}
			for _, it := range batch {
				it.Key = store.EncodeKey(e.ID, it.Key)
				items = append(items, it)
			}
			return nil
		})
		if err != nil {
			if ctx.Err() != nil || len(srcs) == 1 {
				return 0, nil, err
			}
			items = items[:before]
			slog.Warn("sync : source en erreur, ses titres sont conservés", "source", e.ID, "type", kind, "err", err)
			res.Warnings = append(res.Warnings, err.Error())
			continue
		}
		received[e.ID] = len(items) - before
	}
	all := make(map[int64]bool, len(items))
	for _, it := range items {
		all[it.Key] = true
	}
	items = withoutCategories(items, opts.ExcludeCategories, &res.Excluded)
	groups, skipped := Group(kind, items, opts.ExcludeGenres)
	res.Excluded += skipped
	slog.Info("sync : regroupement", "type", kind, "publications", len(items), "titres", len(groups))
	for i := 0; i < len(groups); i += 500 {
		if err := s.st.UpsertGroups(ctx, groups[i:min(i+500, len(groups))], start); err != nil {
			return 0, nil, err
		}
	}
	// Publications écartées par les exclusions : retirées tout de suite, sans passer par le garde-fou de la purge
	// (un tri des catégories retire volontairement bien plus de 20 % du catalogue).
	for _, g := range groups {
		for _, st := range g.Streams {
			delete(all, st.Key)
		}
	}
	dropped := make([]int64, 0, len(all))
	for k := range all {
		dropped = append(dropped, k)
	}
	if n, err := s.st.DropStreams(ctx, kind, dropped); err != nil {
		return 0, nil, err
	} else if n > 0 {
		slog.Info("sync : titres retirés par les exclusions", "type", kind, "nb", n)
	}
	return len(groups), received, nil
}

// Group regroupe des publications en titres : même identifiant TMDb ou IMDb déclaré, sinon même nom nettoyé et même
// année. Les métadonnées du titre viennent de la publication de plus petite clé (stable d'une synchro à l'autre),
// complétées par les autres. Renvoie aussi le nombre de publications exclues par genre.
func Group(kind string, items []source.Item, exclude []string) ([]store.Group, int) {
	byKey := map[string]int{}
	var out []store.Group
	skipped := 0
	for _, it := range items {
		if it.Key == 0 {
			continue
		}
		if it.Year == 0 {
			// Beaucoup de fournisseurs ne remplissent pas l'année mais l'écrivent dans le nom : « Film (2016) ».
			it.Year = YearFromName(it.Name)
		}
		name, tags := DisplayName(it.Name, it.Year)
		if name == "" {
			continue
		}
		genres := normGenres(it.Genres)
		if excluded(exclude, genres) {
			skipped++
			continue
		}
		ident := IdentKey(it.TMDBID, it.IMDBID, name, it.Year)
		if ident == "" {
			continue
		}
		var added, modified int64
		if !it.Added.IsZero() {
			added = it.Added.Unix()
		}
		if !it.Modified.IsZero() {
			modified = it.Modified.Unix()
		}
		st := store.Stream{Kind: kind, Key: it.Key, Name: it.Name, Category: it.Category, Container: it.Container,
			Tags: strings.Join(tags, ","), AddedAt: added, ModifiedAt: modified}
		t := store.Title{Kind: kind, SourceID: it.Key, Ident: ident, Name: name, Year: it.Year,
			Description: strings.TrimSpace(it.Description), Genres: genres, Rating: it.Rating, Poster: it.Poster,
			TMDBID: it.TMDBID, Duration: it.Duration, AddedAt: added}
		i, ok := byKey[ident]
		if !ok {
			byKey[ident] = len(out)
			out = append(out, store.Group{Title: t, Streams: []store.Stream{st}})
			continue
		}
		g := &out[i]
		g.Streams = append(g.Streams, st)
		if it.Key < g.Title.SourceID {
			t = fillTitle(t, g.Title)
			t.AddedAt = earliest(t.AddedAt, g.Title.AddedAt)
			g.Title = t
		} else {
			g.Title = fillTitle(g.Title, t)
			g.Title.AddedAt = earliest(g.Title.AddedAt, t.AddedAt)
		}
	}
	return out, skipped
}

// fillTitle complète les champs vides de t avec ceux de other.
func fillTitle(t, other store.Title) store.Title {
	if t.Year == 0 {
		t.Year = other.Year
	}
	if t.Description == "" {
		t.Description = other.Description
	}
	if t.Genres == "" {
		t.Genres = other.Genres
	}
	if t.Rating == 0 {
		t.Rating = other.Rating
	}
	if t.Poster == "" {
		t.Poster = other.Poster
	}
	if t.TMDBID == "" {
		t.TMDBID = other.TMDBID
	}
	if t.Duration == 0 {
		t.Duration = other.Duration
	}
	return t
}

// earliest garde la première date d'ajout connue (0 : inconnue).
func earliest(a, b int64) int64 {
	switch {
	case a == 0:
		return b
	case b == 0:
		return a
	}
	return min(a, b)
}

func excluded(exclude []string, genres string) bool {
	if len(exclude) == 0 || genres == "" {
		return false
	}
	g := strings.ToLower(genres)
	for _, x := range exclude {
		if strings.Contains(g, x) {
			return true
		}
	}
	return false
}

var (
	providerPrefix = regexp.MustCompile(`^\s*(?:\|{1,2}\s*[A-Z0-9]{2,6}\s*\|{1,2}\s*|[A-Z][A-Z0-9]{1,5}\s*\|{1,2}\s*|[A-Z]{2,3}\s+-\s+)`)
	trailingYear   = regexp.MustCompile(`\s*[(\[](\d{4})[)\]]\s*$`)
)

// CleanName retire le préfixe fournisseur (« FR | », « |FR| »…) et l'année finale quand elle double le champ year.
func CleanName(name string, year int) string {
	n := strings.TrimSpace(providerPrefix.ReplaceAllString(name, ""))
	if m := trailingYear.FindStringSubmatch(n); m != nil {
		if y, _ := strconv.Atoi(m[1]); year == 0 || y == year {
			n = strings.TrimSpace(n[:len(n)-len(m[0])])
		}
	}
	if n == "" {
		return strings.TrimSpace(name)
	}
	return n
}

func normGenres(s string) string {
	var out []string
	for _, g := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '/' || r == '|' }) {
		if g = strings.TrimSpace(g); g != "" {
			out = append(out, g)
		}
	}
	return strings.Join(out, ",")
}

// syncChannels importe les chaînes de TV en direct (hors catégories exclues) et retire celles qui ont disparu, avec le
// même garde-fou que pour les films : une liste vide ou une disparition massive ne supprime rien.
func (s *Syncer) syncChannels(ctx context.Context, sid int64, src source.Live, opts Options, res *Status) error {
	start := time.Now()
	chs, err := src.Channels(ctx)
	if err != nil {
		return fmt.Errorf("chaînes : %w", err)
	}
	lo, hi := store.KeyRange(sid)
	for i := range chs {
		chs[i].Key = store.EncodeKey(sid, chs[i].Key)
	}
	skip := make(map[string]bool, len(opts.ExcludeCategories))
	for _, c := range opts.ExcludeCategories {
		skip[strings.TrimSpace(c)] = true
	}
	kept := make([]store.Channel, 0, len(chs))
	var dropped []int64
	for _, c := range chs {
		if separatorChannel(c.Name) {
			continue // fausse chaîne servant de titre de section chez le fournisseur
		}
		if skip[strings.TrimSpace(c.Category)] {
			dropped = append(dropped, c.Key)
			res.Excluded++
			continue
		}
		kept = append(kept, store.Channel{Key: c.Key, Num: c.Num, Name: CleanName(c.Name, 0), RawName: c.Name, Logo: c.Logo,
			Category: c.Category, EPGID: c.EPGID, Archive: c.Archive})
	}
	if len(chs) == 0 {
		// Compte sans TV en direct, ou panne du fournisseur : on garde les chaînes existantes.
		total, _, err := s.st.StaleSourceChannels(ctx, lo, hi, start)
		if err == nil && total > 0 {
			res.Warnings = append(res.Warnings, "aucune chaîne reçue : liste des chaînes conservée")
		}
		return err
	}
	if err := s.st.UpsertChannels(ctx, kept, start); err != nil {
		return err
	}
	// Chaînes écartées par les exclusions : retirées tout de suite (comme pour les films).
	if _, err := s.st.DropChannels(ctx, dropped); err != nil {
		return err
	}
	total, stale, err := s.st.StaleSourceChannels(ctx, lo, hi, start)
	if err != nil {
		return err
	}
	if total >= 100 && float64(stale) > maxPurgeShare*float64(total) {
		slog.Warn("sync : trop de chaînes disparues d'un coup, suppression suspendue", "disparues", stale, "total", total)
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d chaînes sur %d ont disparu chez le fournisseur : suppression suspendue par prudence", stale, total))
	} else if _, err := s.st.PurgeSourceChannels(ctx, lo, hi, start); err != nil {
		return err
	}
	if n, err := s.st.RelinkFavorites(ctx); err != nil {
		slog.Warn("sync : rattachement des chaînes favorites", "err", err)
	} else if n > 0 {
		slog.Info("chaînes favorites rattachées", "nb", n)
	}
	res.Channels += len(kept)
	slog.Info("sync : chaînes", "reçues", len(chs), "importées", len(kept))
	return nil
}

// Guide des programmes : le fichier du fournisseur est lourd, il n'est relu que toutes les guideEvery. On garde les
// émissions des chaînes importées, de guidePast avant maintenant à guideAhead après.
const (
	guideEvery = 12 * time.Hour
	guidePast  = 3 * time.Hour
	guideAhead = 36 * time.Hour
)

// externalGuide lit un guide XMLTV choisi dans l'administration (à la place de celui du fournisseur).
type externalGuide string

func (g externalGuide) Guide(ctx context.Context, h source.GuideHandler) error {
	return xmltv.Fetch(ctx, string(g), "Kinoria", h)
}

// guideSource choisit le guide à lire : l'adresse externe réglée, sinon celui de la source (nil s'il n'y en a pas).
func guideSource(src source.Source, opts Options) source.Guide {
	if opts.GuideURL != "" {
		return externalGuide(opts.GuideURL)
	}
	if g, ok := src.(source.Guide); ok {
		return g
	}
	return nil
}

var qualityWords = regexp.MustCompile(`(?i)\b(hd|fhd|uhd|sd|4k|hevc|h265|h264|1080p?|720p?|backup)\b`)

// channelFold réduit un nom de chaîne pour le rapprocher de celui d'un guide : « TF1 HD » et « TF1 » se valent.
func channelFold(name string) string {
	return store.Fold(qualityWords.ReplaceAllString(name, " "))
}

// guideMatcher associe les chaînes d'un guide aux nôtres : même identifiant de guide d'abord, sinon même nom affiché.
type guideMatcher struct {
	byID    map[string]string   // identifiant de guide (minuscules) → clé
	byName  map[string][]string // nom réduit → clés des chaînes sans correspondance par identifiant
	matched map[string][]string // identifiant de chaîne du guide → clés retenues
	direct  map[string]bool     // clés trouvées par identifiant dans les chaînes du guide
	names   map[string][]string // identifiant de chaîne du guide → noms affichés (en attendant les programmes)
	ready   bool
}

func newGuideMatcher(chs []store.Channel) *guideMatcher {
	m := &guideMatcher{byID: map[string]string{}, byName: map[string][]string{}, matched: map[string][]string{},
		direct: map[string]bool{}, names: map[string][]string{}}
	for _, c := range chs {
		key := store.GuideKey(c)
		if c.EPGID != "" {
			m.byID[strings.ToLower(c.EPGID)] = key
		}
		if f := channelFold(c.Name); f != "" {
			m.byName[f] = append(m.byName[f], key)
		}
	}
	return m
}

// channel note une chaîne du guide ; le rapprochement se fait au premier programme, quand toutes sont connues.
func (m *guideMatcher) channel(id string, names []string) {
	m.names[id] = names
	if key, ok := m.byID[strings.ToLower(id)]; ok {
		m.direct[key] = true
	}
}

func (m *guideMatcher) prepare() {
	m.ready = true
	for id, names := range m.names {
		if key, ok := m.byID[strings.ToLower(id)]; ok {
			m.matched[id] = []string{key}
			continue
		}
		seen := map[string]bool{}
		for _, n := range names {
			for _, key := range m.byName[channelFold(n)] {
				if !m.direct[key] && !seen[key] {
					seen[key] = true
					m.matched[id] = append(m.matched[id], key)
				}
			}
		}
	}
	m.names = nil
}

// keys renvoie les clés de nos chaînes pour une chaîne du guide.
func (m *guideMatcher) keys(id string) []string {
	if !m.ready {
		m.prepare()
	}
	if k, ok := m.matched[id]; ok {
		return k
	}
	if key, ok := m.byID[strings.ToLower(id)]; ok { // guide sans liste de chaînes
		return []string{key}
	}
	return nil
}

func (s *Syncer) syncGuide(ctx context.Context, src source.Guide, res *Status) error {
	if time.Since(s.st.GuideAt(ctx)) < guideEvery {
		return nil
	}
	chs, err := s.st.Channels(ctx)
	if err != nil || len(chs) == 0 {
		return err // aucune chaîne : rien à lire
	}
	s.setPhase("guide des programmes")
	m := newGuideMatcher(chs)
	now := time.Now()
	from, to := now.Add(-guidePast), now.Add(guideAhead)
	var kept []store.Programme
	read := 0
	covered := map[string]bool{}
	if err := src.Guide(ctx, source.GuideHandler{
		Channel: m.channel,
		Programme: func(p source.Programme) error {
			read++
			if !p.Stop.After(from) || !p.Start.Before(to) {
				return nil
			}
			for _, key := range m.keys(p.Channel) {
				covered[key] = true
				kept = append(kept, store.Programme{EPGID: key, Start: p.Start, Stop: p.Stop, Title: p.Title,
					Description: p.Description, Category: p.Category})
			}
			return nil
		},
	}); err != nil {
		return err
	}
	if len(kept) == 0 {
		// Guide vide ou sans rapport avec nos chaînes (panne, guide d'un autre pays) : on garde l'ancien.
		res.Warnings = append(res.Warnings, fmt.Sprintf("guide des programmes : aucune émission pour les chaînes importées (%d lues)", read))
		return s.st.SetGuideAt(ctx, now)
	}
	if err := s.st.ReplaceGuide(ctx, kept, now); err != nil {
		return err
	}
	res.Programmes = len(kept)
	slog.Info("sync : guide des programmes", "lues", read, "gardées", len(kept), "chaînes couvertes", len(covered), "sur", len(chs),
		"durée", time.Since(now).Round(time.Second))
	return nil
}

// separatorPattern repère les fausses chaînes que certains fournisseurs glissent comme titres de section
// (« ▼●★ --- |FR| TNT FRANCE --- », « ##### SPORT ##### ») : suites de tirets, signes égal, dièses ou étoiles,
// ou nom commençant par un symbole décoratif.
var separatorPattern = regexp.MustCompile(`-{3,}|={3,}|#{3,}|\*{3,}|_{3,}|^[\s▼▲►◄●○★☆◆◇■□♦✦✪•]+`)

func separatorChannel(name string) bool {
	return separatorPattern.MatchString(strings.TrimSpace(name))
}
