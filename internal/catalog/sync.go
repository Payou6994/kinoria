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

	"bingarr/internal/dispatcharr"
	"bingarr/internal/store"
)

// Source fournit le client Dispatcharr courant (nil s'il n'est pas configuré) et les genres exclus.
type Source func() (*dispatcharr.Client, []string)

type Syncer struct {
	source Source
	st     *store.Store
	enrich func(context.Context)

	mu      sync.Mutex
	running bool
	last    Status
}

type Status struct {
	Running  bool      `json:"running"`
	Phase    string    `json:"phase,omitempty"`
	Started  time.Time `json:"started,omitempty"`
	Finished time.Time `json:"finished,omitempty"`
	Movies   int       `json:"movies"`
	Series   int       `json:"series"`
	Excluded int       `json:"excluded"`
	Error    string    `json:"error,omitempty"`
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
		slog.Info("sync terminée", "films", res.Movies, "series", res.Series, "exclus", res.Excluded, "durée", res.Finished.Sub(res.Started).Round(time.Second))
	}
	s.mu.Lock()
	s.running, s.last = false, res
	s.mu.Unlock()
	return true
}

var ErrNotConfigured = errors.New("Dispatcharr n'est pas configuré")

func (s *Syncer) run(ctx context.Context, res *Status) error {
	src, exclude := s.source()
	if src == nil {
		return ErrNotConfigured
	}
	s.setPhase("dispatcharr")
	for _, k := range []struct{ kind, path string }{{"movie", "/api/vod/movies/"}, {"series", "/api/vod/series/"}} {
		start := time.Now()
		n, page := 0, 0
		err := src.EachPage(ctx, k.path, func(items []map[string]any, total int) error {
			page++
			if page%25 == 1 {
				slog.Info("sync en cours", "type", k.kind, "page", page, "lus", n, "total", total)
			}
			batch := make([]store.Title, 0, len(items))
			for _, it := range items {
				t := toTitle(k.kind, it)
				if t.SourceID == 0 || t.Name == "" {
					continue
				}
				if excluded(exclude, t.Genres) {
					res.Excluded++
					continue
				}
				batch = append(batch, t)
			}
			n += len(batch)
			return s.st.Upsert(ctx, batch, start)
		})
		if err != nil {
			return err
		}
		purged, err := s.st.Purge(ctx, k.kind, start)
		if err != nil {
			return fmt.Errorf("purge %s: %w", k.kind, err)
		}
		if purged > 0 {
			slog.Info("titres retirés", "type", k.kind, "nb", purged)
		}
		if k.kind == "movie" {
			res.Movies = n
		} else {
			res.Series = n
		}
	}
	if s.enrich != nil {
		s.setPhase("tmdb")
		s.enrich(ctx)
	}
	return nil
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

func toTitle(kind string, m map[string]any) store.Title {
	return store.Title{
		Kind:        kind,
		SourceID:    int64(num(m["id"])),
		UUID:        str(m["uuid"]),
		Name:        CleanName(str(m["name"]), int(num(m["year"]))),
		Year:        int(num(m["year"])),
		Description: strings.TrimSpace(firstStr(m, "description", "plot")),
		Genres:      normGenres(str(m["genre"])),
		Rating:      num(m["rating"]),
		Poster:      logo(m["logo"]),
		TMDBID:      str(m["tmdb_id"]),
		Duration:    int(num(m["duration_secs"])),
	}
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

func logo(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any:
		return firstStr(x, "url", "cache_url")
	}
	return ""
}

func firstStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := str(m[k]); s != "" {
			return s
		}
	}
	return ""
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

func num(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	}
	return 0
}
