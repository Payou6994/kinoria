package api

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"bingarr/internal/catalog"
	"bingarr/internal/store"
)

type Server struct {
	st   *store.Store
	sync *catalog.Syncer
	web  fs.FS
}

func New(st *store.Store, sync *catalog.Syncer, web fs.FS) http.Handler {
	s := &Server{st: st, sync: sync, web: web}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/home", s.home)
	mux.HandleFunc("GET /api/titles/{id}", s.title)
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

const rowSize = 30

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	kinds := []string{"movie", "series"}
	if k := r.URL.Query().Get("kind"); k == "movie" || k == "series" {
		kinds = []string{k}
	}
	label := map[string]string{"movie": "Films", "series": "Séries"}

	var rows []row
	for _, k := range kinds {
		items, err := s.st.Latest(ctx, k, rowSize)
		if err != nil {
			fail(w, err)
			return
		}
		rows = append(rows, row{ID: "latest-" + k, Title: map[string]string{"movie": "Films ajoutés récemment", "series": "Séries ajoutées récemment"}[k], Items: items})
	}
	for _, k := range kinds {
		n := 6
		if len(kinds) == 2 && k == "series" {
			n = 4
		}
		genres, err := s.st.TopGenres(ctx, k, n)
		if err != nil {
			fail(w, err)
			return
		}
		for _, g := range genres {
			items, err := s.st.ByGenre(ctx, k, g.Name, rowSize)
			if err != nil {
				fail(w, err)
				return
			}
			rows = append(rows, row{ID: k + "-" + g.Name, Title: label[k] + " · " + g.Name, Items: items})
		}
	}
	featured, err := s.st.Featured(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]any{"featured": featured, "rows": rows})
}

func (s *Server) title(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "id invalide", http.StatusBadRequest)
		return
	}
	t, err := s.st.Get(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	if t == nil {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, t)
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
