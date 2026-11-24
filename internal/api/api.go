package api

import (
	"context"
	"encoding/json"
	"errors"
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
	start int64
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
	mux.HandleFunc("GET /api/person", s.person)
	mux.HandleFunc("GET /api/profiles", s.profiles)
	mux.HandleFunc("POST /api/profiles", s.createProfile)
	mux.HandleFunc("DELETE /api/profiles/{pid}", s.deleteProfile)
	mux.HandleFunc("GET /api/profiles/{pid}/list", s.myList)
	mux.HandleFunc("GET /api/profiles/{pid}/list/ids", s.myListIDs)
	mux.HandleFunc("PUT /api/profiles/{pid}/list/{id}", s.setInList(true))
	mux.HandleFunc("DELETE /api/profiles/{pid}/list/{id}", s.setInList(false))
	mux.HandleFunc("GET /api/sync", s.syncStatus)
	mux.HandleFunc("POST /api/sync", s.syncStart)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	mux.Handle("/", spa(web))
	return mux
}

type row struct {
	ID    string        `json:"id"`
	Title string        `json:"title"`
	Type  string        `json:"type,omitempty"`
	Items []store.Title `json:"items"`
}

type rowDef struct {
	id, title string
	f         store.Filter
	order     string
}

func top10(id, title, kind string) rowDef {
	return rowDef{id: id, title: title, f: store.Filter{Kind: kind}, order: "trending"}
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
			var items []store.Title
			var err error
			typ := ""
			if d.order == "trending" {
				typ = "top10"
				items, err = s.st.Trending(ctx, d.f, 10)
			} else {
				items, err = s.st.List(ctx, d.f, d.order, rowSize)
			}
			if err != nil {
				fail(w, err)
				return
			}
			if len(items) >= 4 {
				s.markNew(ctx, items)
				rows = append(rows, row{ID: d.id, Title: d.title, Type: typ, Items: items})
			}
		}
		s.storeRows(key, rows)
	}
	featured, err := s.st.Featured(ctx, store.Filter{Kind: kind, Genre: genre})
	if err != nil {
		fail(w, err)
		return
	}
	if featured != nil {
		s.markNew(ctx, []store.Title{*featured})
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
			top10("top10", "Top 10 des "+strings.ToLower(label), kind),
			{"top", "Les mieux notés", store.Filter{Kind: kind}, "rating"},
			{"recent", "Sortis récemment", store.Filter{Kind: kind, MinYear: year - 1}, "rating"},
		}
		if kind == "series" {
			defs[0].title = "Séries ajoutées récemment"
			defs[2].title = "Les mieux notées"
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
		top10("top10-movies", "Top 10 des films", "movie"),
		{"top-movies", "Films les mieux notés", movie, "rating"},
		{"new-series", "Nouvelles séries", series, "added"},
		top10("top10-series", "Top 10 des séries", "series"),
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
	s.titlesJSON(w, r, ts, err)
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
		one := []store.Title{*t}
		s.markNew(r.Context(), one)
		writeJSON(w, one[0])
	}
}

func (s *Server) similar(w http.ResponseWriter, r *http.Request) {
	t := s.getTitle(w, r)
	if t == nil {
		return
	}
	items, err := s.st.Similar(r.Context(), t, 12)
	s.titlesJSON(w, r, items, err)
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	items, err := s.st.Search(r.Context(), r.URL.Query().Get("q"), 60)
	s.titlesJSON(w, r, items, err)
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

const newFor = 7 * 24 * time.Hour

// markNew signale les titres ajoutés depuis moins de 7 jours, hors premier import du catalogue.
func (s *Server) markNew(ctx context.Context, items []store.Title) {
	s.mu.Lock()
	start := s.start
	s.mu.Unlock()
	if start == 0 {
		v, err := s.st.CatalogStart(ctx)
		if err != nil || v == 0 {
			return
		}
		s.mu.Lock()
		s.start = v
		s.mu.Unlock()
		start = v
	}
	limit := time.Now().Add(-newFor).Unix()
	for i := range items {
		a := items[i].AddedAt
		items[i].New = a > start+86400 && a > limit
	}
}

func (s *Server) titlesJSON(w http.ResponseWriter, r *http.Request, items []store.Title, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	s.markNew(r.Context(), items)
	writeJSON(w, items)
}

func (s *Server) person(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		http.Error(w, "name requis", http.StatusBadRequest)
		return
	}
	items, err := s.st.Person(r.Context(), name, 100)
	s.titlesJSON(w, r, items, err)
}

func pathID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil && id > 0
}

func (s *Server) profiles(w http.ResponseWriter, r *http.Request) {
	ps, err := s.st.Profiles(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, ps)
}

func (s *Server) createProfile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
		http.Error(w, "JSON invalide", http.StatusBadRequest)
		return
	}
	p, err := s.st.CreateProfile(r.Context(), in.Name)
	switch {
	case errors.Is(err, store.ErrInvalid):
		http.Error(w, "nom invalide (1 à 30 caractères)", http.StatusBadRequest)
	case errors.Is(err, store.ErrConflict):
		http.Error(w, "ce profil existe déjà", http.StatusConflict)
	case err != nil:
		fail(w, err)
	default:
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, p)
	}
}

func (s *Server) deleteProfile(w http.ResponseWriter, r *http.Request) {
	pid, ok := pathID(r, "pid")
	if !ok {
		http.Error(w, "id invalide", http.StatusBadRequest)
		return
	}
	if err := s.st.DeleteProfile(r.Context(), pid); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) myList(w http.ResponseWriter, r *http.Request) {
	pid, ok := pathID(r, "pid")
	if !ok {
		http.Error(w, "id invalide", http.StatusBadRequest)
		return
	}
	items, err := s.st.MyList(r.Context(), pid)
	s.titlesJSON(w, r, items, err)
}

func (s *Server) myListIDs(w http.ResponseWriter, r *http.Request) {
	pid, ok := pathID(r, "pid")
	if !ok {
		http.Error(w, "id invalide", http.StatusBadRequest)
		return
	}
	ids, err := s.st.MyListIDs(r.Context(), pid)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, ids)
}

func (s *Server) setInList(in bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pid, ok1 := pathID(r, "pid")
		id, ok2 := pathID(r, "id")
		if !ok1 || !ok2 {
			http.Error(w, "id invalide", http.StatusBadRequest)
			return
		}
		if err := s.st.SetInList(r.Context(), pid, id, in); err != nil {
			if strings.Contains(err.Error(), "FOREIGN KEY") {
				http.NotFound(w, r)
				return
			}
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
