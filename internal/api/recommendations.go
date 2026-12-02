package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"kinoria/internal/store"
)

// Recommendations per profile (ticket #25): "Because you watched X" for the last titles watched, based on
// TMDb recommendations (fetched on demand, kept 14 days) and limited to the catalog.

const (
	recsSources = 3                   // watched titles used as starting points (one row each)
	recsRowSize = 20                  // titles per row
	recsMaxAge  = 14 * 24 * time.Hour // TMDb recommendations kept in cache
)

type recsRow struct {
	Because store.Title   `json:"because"` // watched title (name, type)
	Items   []store.Title `json:"items"`
}

// recommendations: GET /api/profiles/{pid}/recommendations — "Because you watched…" rows.
func (s *Server) recommendations(w http.ResponseWriter, r *http.Request) {
	pid, ok := s.ownedProfile(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	sources, err := s.st.RecentlyWatched(ctx, pid, recsSources)
	if err != nil {
		fail(w, err)
		return
	}
	viewer := s.viewer(r)
	out := []recsRow{}
	for _, src := range viewer.filter(sources) {
		s.ensureRecs(ctx, src.Kind, src.TMDBID)
		items, err := s.st.Recommended(ctx, pid, src.Kind, src.TMDBID, recsRowSize)
		if err != nil {
			fail(w, err)
			return
		}
		items = viewer.filter(items)
		if len(items) < 4 {
			continue
		}
		light(items)
		s.markNew(ctx, items)
		because := []store.Title{src}
		light(because)
		out = append(out, recsRow{Because: because[0], Items: items})
	}
	writeJSON(w, out)
}

// ensureRecs fetches a title's TMDb recommendations if they are missing or older than 14 days. Without a TMDb
// key or on failure, the old ones (if any) are used.
func (s *Server) ensureRecs(ctx context.Context, kind, tmdbID string) {
	at, err := s.st.RecsFetched(ctx, kind, tmdbID)
	if err != nil || time.Since(at) < recsMaxAge {
		return
	}
	tm := s.app.TMDB()
	if tm == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	ids, err := tm.Recommendations(ctx, kind, tmdbID)
	if err != nil {
		slog.Warn("tmdb: recommendations", "title", tmdbID, "err", err)
		return
	}
	if err := s.st.SetRecs(ctx, kind, tmdbID, ids); err != nil {
		slog.Warn("recommendations: save", "err", err)
	}
}
