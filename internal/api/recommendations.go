package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"kinoria/internal/store"
)

// Recommandations par profil (ticket #25) : « Parce que vous avez regardé X » pour les derniers titres regardés,
// d'après les recommandations TMDb (récupérées à la demande, gardées 14 jours) et limitées au catalogue.

const (
	recsSources = 3                   // titres regardés pris comme point de départ (une rangée chacun)
	recsRowSize = 20                  // titres par rangée
	recsMaxAge  = 14 * 24 * time.Hour // recommandations TMDb gardées en cache
)

type recsRow struct {
	Because store.Title   `json:"because"` // titre regardé (nom, type)
	Items   []store.Title `json:"items"`
}

// recommendations : GET /api/profiles/{pid}/recommendations — rangées « Parce que vous avez regardé… ».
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

// ensureRecs récupère les recommandations TMDb d'un titre si elles manquent ou ont plus de 14 jours. Sans clé TMDb
// ou en cas d'échec, les anciennes (s'il y en a) servent.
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
		slog.Warn("tmdb : recommandations", "titre", tmdbID, "err", err)
		return
	}
	if err := s.st.SetRecs(ctx, kind, tmdbID, ids); err != nil {
		slog.Warn("recommandations : enregistrement", "err", err)
	}
}
