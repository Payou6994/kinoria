package api

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"bingarr/internal/catalog"
	"bingarr/internal/store"
)

type Server struct {
	st   *store.Store
	sync *catalog.Syncer
	web  fs.FS

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	rows []row
	at   time.Time
}

const (
	rowSize  = 40
	cacheTTL = 10 * time.Minute
)

func New(st *store.Store, sync *catalog.Syncer, web fs.FS) http.Handler {
	s := &Server{st: st, sync: sync, web: web, cache: map[string]cached{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/home", s.home)
	mux.HandleFunc("GET /api/genres", s.genres)
	mux.HandleFunc("GET /api/titles", s.titles)
	mux.HandleFunc("GET /api/titles/{id}", s.title)
	mux.HandleFunc("GET /api/titles/{id}/similar", s.similar)
	mux.HandleFunc("GET /api/search", s.search)
	mux.HandleFunc("GET /api/sync", s.syncStatus)
	mux.HandleFunc("POST /api/sync", s.syncStart)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	mux.Handle("/", spa(web))
	return mux
}

type row struct {
	ID    string        `json:"id"`
	Title string        `json:"title"`
	Items []store.Title `json:"items"`
}

type rowDef struct {
	id, title string
	f         store.Filter
	order     string
}

// home construit la page d'accueil (view vide), une page Films/Séries (kind) éventuellement filtrée par genre, ou les nouveautés (view=new).
func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	kind, genre, view := q.Get("kind"), q.Get("genre"), q.Get("view")
	if kind != "movie" && kind != "series" {
		kind = ""
	}
	key := view + "|" + kind + "|" + genre

	rows, ok := s.cachedRows(key)
	if !ok {
		defs, err := s.rowDefs(ctx, view, kind, genre)
		if err != nil {
			fail(w, err)
			return
		}
		for _, d := range defs {
			items, err := s.st.List(ctx, d.f, d.order, rowSize)
			if err != nil {
				fail(w, err)
				return
			}
			if len(items) >= 4 {
				rows = append(rows, row{ID: d.id, Title: d.title, Items: items})
			}
		}
		s.storeRows(key, rows)
	}
	featured, err := s.st.Featured(ctx, store.Filter{Kind: kind, Genre: genre})
	if err != nil {
		fail(w, err)
		return
	}
	if rows == nil {
		rows = []row{}
	}
	writeJSON(w, map[string]any{"featured": featured, "rows": rows})
}

func (s *Server) rowDefs(ctx context.Context, view, kind, genre string) ([]rowDef, error) {
	year := time.Now().Year()
	movie, series := store.Filter{Kind: "movie"}, store.Filter{Kind: "series"}
	switch {
	case view == "new":
		return []rowDef{
			{"new-movies", "Nouveaux films", movie, "added"},
			{"new-series", "Nouvelles séries", series, "added"},
			{"recent-movies", "Films sortis récemment", store.Filter{Kind: "movie", MinYear: year - 1}, "rating"},
			{"recent-series", "Séries récentes", store.Filter{Kind: "series", MinYear: year - 1}, "rating"},
		}, nil
	case genre != "":
		f := func(min, max int) store.Filter {
			return store.Filter{Kind: kind, Genre: genre, MinYear: min, MaxYear: max}
		}
		return []rowDef{
			{"top", "Les mieux notés", f(0, 0), "rating"},
			{"added", "Ajoutés récemment", f(0, 0), "added"},
			{"recent", "Sortis ces dernières années", f(year-3, 0), "rating"},
			{"2010s", "Années 2010", f(2010, 2019), "rating"},
			{"2000s", "Années 2000", f(2000, 2009), "rating"},
			{"90s", "Années 90", f(1990, 1999), "rating"},
			{"classics", "Classiques", f(0, 1989), "rating"},
		}, nil
	case kind != "":
		label := map[string]string{"movie": "Films", "series": "Séries"}[kind]
		defs := []rowDef{
			{"added", label + " ajoutés récemment", store.Filter{Kind: kind}, "added"},
			{"top", "Les mieux notés", store.Filter{Kind: kind}, "rating"},
			{"recent", "Sortis récemment", store.Filter{Kind: kind, MinYear: year - 1}, "rating"},
		}
		if kind == "series" {
			defs[0].title = "Séries ajoutées récemment"
			defs[1].title = "Les mieux notées"
		}
		gs, err := s.st.TopGenres(ctx, kind, 10)
		if err != nil {
			return nil, err
		}
		for _, g := range gs {
			defs = append(defs, rowDef{"g-" + g.Name, g.Name, store.Filter{Kind: kind, Genre: g.Name}, "rating"})
		}
		return defs, nil
	}
	defs := []rowDef{
		{"new-movies", "Nouveaux films", movie, "added"},
		{"top-movies", "Films les mieux notés", movie, "rating"},
		{"new-series", "Nouvelles séries", series, "added"},
		{"top-series", "Séries les mieux notées", series, "rating"},
	}
	mg, err := s.st.TopGenres(ctx, "movie", 5)
	if err != nil {
		return nil, err
	}
	sg, err := s.st.TopGenres(ctx, "series", 5)
	if err != nil {
		return nil, err
	}
	for i := 0; i < max(len(mg), len(sg)); i++ {
		if i < len(mg) {
			defs = append(defs, rowDef{"mg-" + mg[i].Name, "Films · " + mg[i].Name, store.Filter{Kind: "movie", Genre: mg[i].Name}, "rating"})
		}
		if i < len(sg) {
			defs = append(defs, rowDef{"sg-" + sg[i].Name, "Séries · " + sg[i].Name, store.Filter{Kind: "series", Genre: sg[i].Name}, "rating"})
		}
	}
	return defs, nil
}

func (s *Server) cachedRows(key string) ([]row, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cache[key]
	if !ok || time.Since(c.at) > cacheTTL {
		return nil, false
	}
	return c.rows, true
}

func (s *Server) storeRows(key string, rows []row) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cache[key] = cached{rows: rows, at: time.Now()}
}

func (s *Server) genres(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if kind != "movie" && kind != "series" {
		http.Error(w, "kind=movie|series requis", http.StatusBadRequest)
		return
	}
	gs, err := s.st.TopGenres(r.Context(), kind, 40)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, gs)
}

func (s *Server) titles(w http.ResponseWriter, r *http.Request) {
	var ids []int64
	for _, p := range strings.Split(r.URL.Query().Get("ids"), ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64); err == nil {
			ids = append(ids, id)
		}
		if len(ids) == 200 {
			break
		}
	}
	ts, err := s.st.GetMany(r.Context(), ids)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, ts)
}

func (s *Server) getTitle(w http.ResponseWriter, r *http.Request) *store.Title {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "id invalide", http.StatusBadRequest)
		return nil
	}
	t, err := s.st.Get(r.Context(), id)
	if err != nil {
		fail(w, err)
		return nil
	}
	if t == nil {
		http.NotFound(w, r)
	}
	return t
}

func (s *Server) title(w http.ResponseWriter, r *http.Request) {
	if t := s.getTitle(w, r); t != nil {
		writeJSON(w, t)
	}
}

func (s *Server) similar(w http.ResponseWriter, r *http.Request) {
	t := s.getTitle(w, r)
	if t == nil {
		return
	}
	items, err := s.st.Similar(r.Context(), t, 12)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, items)
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	items, err := s.st.Search(r.Context(), r.URL.Query().Get("q"), 60)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, items)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.st.Ping(r.Context()); err != nil {
		fail(w, err)
		return
	}
	counts, err := s.st.Counts(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]any{"status": "ok", "titles": counts})
}

func (s *Server) syncStatus(w http.ResponseWriter, r *http.Request) {
	if s.sync == nil {
		writeJSON(w, map[string]any{"enabled": false})
		return
	}
	writeJSON(w, s.sync.Status())
}

func (s *Server) syncStart(w http.ResponseWriter, r *http.Request) {
	if s.sync == nil {
		http.Error(w, "Dispatcharr non configuré", http.StatusServiceUnavailable)
		return
	}
	if s.sync.Status().Running {
		http.Error(w, "sync déjà en cours", http.StatusConflict)
		return
	}
	go s.sync.Run(context.WithoutCancel(r.Context()))
	w.WriteHeader(http.StatusAccepted)
}

// spa sert le front embarqué et renvoie index.html pour les routes côté client.
func spa(web fs.FS) http.Handler {
	files := http.FileServerFS(web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if _, err := fs.Stat(web, p); err == nil {
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, web, "index.html")
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("encode json", "err", err)
	}
}

func fail(w http.ResponseWriter, err error) {
	slog.Error("api", "err", err)
	http.Error(w, "erreur interne", http.StatusInternalServerError)
}
