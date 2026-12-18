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
	"sync/atomic"
	"time"

	"kinoria/internal/source"
	"kinoria/internal/store"
	"kinoria/internal/xmltv"
)

// Options sets what the sync imports.
type Options struct {
	ExcludeGenres     []string // lowercase
	ExcludeCategories []string // provider category names (sources grouped by Kinoria)
	GuideURL          string   // external XMLTV guide; empty: the source's
}

// Entry: a configured source (#1, 2…, see store.EncodeKey), in preference order.
type Entry struct {
	ID  int64
	Src source.Source
}

// Source provides the configured sources (none: not configured), in preference order, and the sync
// options.
type Source func() ([]Entry, Options)

type Syncer struct {
	source Source
	st     *store.Store
	synced []func(context.Context) // steps run after each successful sync

	mu      sync.Mutex
	running bool
	last    Status
	// confirmed: the administrator confirmed the deletion that the previous sync suspended; it applies to the next
	// sync only (forced, during that sync).
	confirmed atomic.Bool
	forced    bool
}

// ConfirmPurge lets the next sync delete what disappeared at the provider, even beyond maxPurgeShare (the
// administrator's « Supprimer quand même »).
func (s *Syncer) ConfirmPurge() { s.confirmed.Store(true) }

// holdPurge tells whether the deletion of stale out of total is suspended (provider outage suspected).
func (s *Syncer) holdPurge(total, stale int, res *Status) bool {
	if total < 100 || float64(stale) <= maxPurgeShare*float64(total) {
		return false
	}
	if s.forced {
		slog.Warn("sync: large deletion confirmed by the administrator", "missing", stale, "total", total)
		return false
	}
	res.PurgeHeld = true
	return true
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
	Warnings   []string  `json:"warnings,omitempty"`  // sync finished with caution (nothing deleted…)
	PurgeHeld  bool      `json:"purgeHeld,omitempty"` // a deletion was suspended: the administrator may confirm it
}

func NewSyncer(st *store.Store, source Source) *Syncer {
	return &Syncer{st: st, source: source}
}

// OnSynced registers a step run after each successful sync (TMDb enrichment, new episodes of followed series). Each
// step must return quickly: long work runs separately.
func (s *Syncer) OnSynced(fn func(context.Context)) { s.synced = append(s.synced, fn) }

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

// Run starts a full sync; returns false if a sync is already running.
func (s *Syncer) Run(ctx context.Context) bool {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return false
	}
	s.running = true
	s.last = Status{Started: time.Now()}
	s.mu.Unlock()

	s.forced = s.confirmed.Swap(false)
	res := s.last
	err := s.run(ctx, &res)
	res.Finished = time.Now()
	if err != nil {
		res.Error = err.Error()
		slog.Error("sync", "err", err)
	} else {
		slog.Info("sync finished", "movies", res.Movies, "series", res.Series, "channels", res.Channels, "excluded", res.Excluded, "duration", res.Finished.Sub(res.Started).Round(time.Second))
		if err := s.st.RefreshQuality(ctx, 0, StreamQuality); err != nil {
			slog.Warn("sync: qualities not recomputed", "err", err)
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
		// Purge per source: a failing source, or one that returns nothing, keeps its titles without touching the others.
		for _, e := range srcs {
			if received[e.ID] == 0 {
				// Warning only if this source had titles of this type (an M3U list has no series).
				lo, hi := store.KeyRange(e.ID)
				if had, _, err := s.st.StaleStreams(ctx, kind, lo, hi, start); err == nil && had > 0 {
					slog.Warn("sync: the source returned no title, nothing is deleted", "source", e.ID, "type", kind)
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
		// An error on channels (account without live TV, outage) does not affect movies and series.
		if err := s.syncChannels(ctx, e.ID, live, opts, res); err != nil {
			if ctx.Err() != nil {
				return err
			}
			slog.Warn("sync: channels not updated", "source", e.ID, "err", err)
			res.Warnings = append(res.Warnings, "chaînes non mises à jour : "+err.Error())
		}
	}
	if guide := guideSource(srcs[0].Src, opts); guide != nil {
		if err := s.syncGuide(ctx, guide, res); err != nil {
			if ctx.Err() != nil {
				return err
			}
			slog.Warn("sync: program guide not updated", "err", err)
			res.Warnings = append(res.Warnings, "guide des programmes non mis à jour : "+err.Error())
		}
	}
	if n, err := s.st.RelinkMyList(ctx); err != nil {
		slog.Warn("sync: reattaching My List", "err", err)
	} else if n > 0 {
		slog.Info("My List reattached to the new catalog", "titles", n)
	}
	if n, err := s.st.RelinkProgress(ctx); err != nil {
		slog.Warn("sync: reattaching playback positions", "err", err)
	} else if n > 0 {
		slog.Info("playback positions reattached to the new catalog", "playbacks", n)
	}
	if err := s.st.Optimize(ctx); err != nil {
		slog.Warn("sync: database statistics", "err", err)
	}
	for _, fn := range s.synced {
		fn(ctx)
	}
	return nil
}

// withoutCategories removes the publications of the categories excluded by the administrator.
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

// maxPurgeShare: beyond this share of the catalog to delete at once, a provider outage is suspected
// (missing categories, partial response) and nothing is deleted.
const maxPurgeShare = 0.2

// purge removes a source's publications that disappeared there, then the titles that have none left.
func (s *Syncer) purge(ctx context.Context, kind string, sid int64, start time.Time, res *Status) error {
	lo, hi := store.KeyRange(sid)
	total, stale, err := s.st.StaleStreams(ctx, kind, lo, hi, start)
	if err != nil {
		return err
	}
	if s.holdPurge(total, stale, res) {
		slog.Warn("sync: too many titles disappeared at once, deletion suspended", "source", sid, "type", kind, "missing", stale, "total", total)
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d %s sur %d ont disparu chez le fournisseur : suppression suspendue par prudence",
			stale, kindLabel(kind), total))
		return nil
	}
	purged, err := s.st.PurgeSourceStreams(ctx, kind, lo, hi, start)
	if err != nil {
		return fmt.Errorf("purge %s: %w", kind, err)
	}
	if purged > 0 {
		slog.Info("titles removed", "source", sid, "type", kind, "count", purged)
	}
	return nil
}

// syncGroups: each entry is a publication; Kinoria groups those of the same title.
// Returns the number of titles.
//
// All sources are read then grouped together (the same movie at two sources: one title, two publications);
// their keys carry the source (store.EncodeKey). received: publications received per source (0: outage or empty list,
// nothing will be purged for it). A failing source does not stop the others, unless it is the only one.
func (s *Syncer) syncGroups(ctx context.Context, srcs []Entry, kind string, opts Options, start time.Time, res *Status) (int, map[int64]int, error) {
	var items []source.Item
	received := map[int64]int{}
	for _, e := range srcs {
		before := len(items)
		err := e.Src.Each(ctx, kind, func(batch []source.Item, total int) error {
			if len(items) == before {
				slog.Info("sync in progress", "source", e.ID, "type", kind, "publications", total)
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
			slog.Warn("sync: source failed, its titles are kept", "source", e.ID, "type", kind, "err", err)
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
	slog.Info("sync: grouping", "type", kind, "publications", len(items), "titles", len(groups))
	for i := 0; i < len(groups); i += 500 {
		if err := s.st.UpsertGroups(ctx, groups[i:min(i+500, len(groups))], start); err != nil {
			return 0, nil, err
		}
	}
	// Publications filtered out by the exclusions: removed right away, bypassing the purge safeguard
	// (sorting categories deliberately removes well over 20% of the catalog).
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
		slog.Info("sync: titles removed by the exclusions", "type", kind, "count", n)
	}
	return len(groups), received, nil
}

// Group groups publications into titles: same declared TMDb or IMDb ID, otherwise same cleaned name and same
// year. The title's metadata comes from the publication with the smallest key (stable from one sync to the next),
// completed by the others. Also returns the number of publications excluded by genre.
func Group(kind string, items []source.Item, exclude []string) ([]store.Group, int) {
	byKey := map[string]int{}
	var out []store.Group
	skipped := 0
	for _, it := range items {
		if it.Key == 0 {
			continue
		}
		if it.Year == 0 {
			// Many providers do not fill in the year but write it in the name: "Film (2016)".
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

// fillTitle fills the empty fields of t with those of other.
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

// earliest keeps the first known date added (0: unknown).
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
		// The genres are stored under their French names: an exclusion typed as the provider writes it
		// (« Reality ») also matches its French name (« Téléréalité »).
		if strings.Contains(g, x) || (x != "" && strings.Contains(g, strings.ToLower(store.CanonGenres(x)))) {
			return true
		}
	}
	return false
}

var (
	providerPrefix = regexp.MustCompile(`^\s*(?:\|{1,2}\s*[A-Z0-9]{2,6}\s*\|{1,2}\s*|[A-Z][A-Z0-9]{1,5}\s*\|{1,2}\s*|[A-Z]{2,3}\s+-\s+)`)
	trailingYear   = regexp.MustCompile(`\s*[(\[](\d{4})[)\]]\s*$`)
)

// CleanName removes the provider prefix ("FR | ", "|FR| "…) and the trailing year when it duplicates the year field.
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
	return store.CanonGenres(s)
}

// syncChannels imports live TV channels (except excluded categories) and removes those that disappeared, with the
// same safeguard as for movies: an empty list or a mass disappearance deletes nothing.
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
			continue // fake channel used as a section title by the provider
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
		// Account without live TV, or provider outage: the existing channels are kept.
		total, _, err := s.st.StaleSourceChannels(ctx, lo, hi, start)
		if err == nil && total > 0 {
			res.Warnings = append(res.Warnings, "aucune chaîne reçue : liste des chaînes conservée")
		}
		return err
	}
	if err := s.st.UpsertChannels(ctx, kept, start); err != nil {
		return err
	}
	// Channels filtered out by the exclusions: removed right away (as for movies).
	if _, err := s.st.DropChannels(ctx, dropped); err != nil {
		return err
	}
	total, stale, err := s.st.StaleSourceChannels(ctx, lo, hi, start)
	if err != nil {
		return err
	}
	if s.holdPurge(total, stale, res) {
		slog.Warn("sync: too many channels disappeared at once, deletion suspended", "missing", stale, "total", total)
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d chaînes sur %d ont disparu chez le fournisseur : suppression suspendue par prudence", stale, total))
	} else if _, err := s.st.PurgeSourceChannels(ctx, lo, hi, start); err != nil {
		return err
	}
	if n, err := s.st.RelinkFavorites(ctx); err != nil {
		slog.Warn("sync: reattaching favorite channels", "err", err)
	} else if n > 0 {
		slog.Info("favorite channels reattached", "count", n)
	}
	res.Channels += len(kept)
	slog.Info("sync: channels", "received", len(chs), "imported", len(kept))
	return nil
}

// Program guide: the provider's file is heavy, it is only reread every guideEvery. We keep the
// programs of the imported channels, from guidePast before now to guideAhead after.
const (
	guideEvery = 12 * time.Hour
	guidePast  = 3 * time.Hour
	guideAhead = 36 * time.Hour
)

// externalGuide reads an XMLTV guide chosen in the administration (instead of the provider's).
type externalGuide string

func (g externalGuide) Guide(ctx context.Context, h source.GuideHandler) error {
	return xmltv.Fetch(ctx, string(g), "Kinoria", h)
}

// guideSource chooses the guide to read: the configured external address, otherwise the source's (nil if there is none).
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

// channelFold reduces a channel name to match it with a guide's: "TF1 HD" and "TF1" are equivalent.
func channelFold(name string) string {
	return store.Fold(qualityWords.ReplaceAllString(name, " "))
}

// guideMatcher associates a guide's channels with ours: same guide ID first, otherwise same display name.
type guideMatcher struct {
	byID    map[string]string   // guide ID (lowercase) → key
	byName  map[string][]string // folded name → keys of channels without an ID match
	matched map[string][]string // guide channel ID → retained keys
	direct  map[string]bool     // keys found by ID in the guide's channels
	names   map[string][]string // guide channel ID → display names (until the programs arrive)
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

// channel records a guide channel; matching happens at the first program, when all are known.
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

// keys returns the keys of our channels for a guide channel.
func (m *guideMatcher) keys(id string) []string {
	if !m.ready {
		m.prepare()
	}
	if k, ok := m.matched[id]; ok {
		return k
	}
	if key, ok := m.byID[strings.ToLower(id)]; ok { // guide without a channel list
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
		return err // no channel: nothing to read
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
		// Empty guide or unrelated to our channels (outage, another country's guide): the old one is kept.
		res.Warnings = append(res.Warnings, fmt.Sprintf("guide des programmes : aucune émission pour les chaînes importées (%d lues)", read))
		return s.st.SetGuideAt(ctx, now)
	}
	if err := s.st.ReplaceGuide(ctx, kept, now); err != nil {
		return err
	}
	res.Programmes = len(kept)
	slog.Info("sync: program guide", "read", read, "kept", len(kept), "channels covered", len(covered), "of", len(chs),
		"duration", time.Since(now).Round(time.Second))
	return nil
}

// separatorPattern spots the fake channels some providers slip in as section titles
// ("▼●★ --- |FR| TNT FRANCE ---", "##### SPORT #####"): runs of dashes, equal signs, hashes or stars,
// or a name starting with a decorative symbol.
var separatorPattern = regexp.MustCompile(`-{3,}|={3,}|#{3,}|\*{3,}|_{3,}|^[\s▼▲►◄●○★☆◆◇■□♦✦✪•]+`)

func separatorChannel(name string) bool {
	return separatorPattern.MatchString(strings.TrimSpace(name))
}
