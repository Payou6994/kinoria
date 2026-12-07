package api

import (
	"log/slog"
	"net/http"
	"strconv"

	"kinoria/internal/tmdb"
)

// collection: GET /api/collections/{id} — a movie saga (ticket #235): its name, overview and images from TMDb, and the
// films of it the catalogue holds, in release order. Unknown, or nothing the profile may watch: 404.
func (s *Server) collection(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	items, err := s.st.CollectionTitles(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	items = s.viewer(r).filter(items)
	if len(items) == 0 {
		http.Error(w, "saga introuvable", http.StatusNotFound)
		return
	}
	s.markNew(r.Context(), items)
	info := tmdb.Collection{Name: tmdb.SagaName(items[0].Collection)}
	if c := s.app.TMDB(); c != nil {
		// TMDb is asked once per catalogue sync (memo); without an answer, the name stored with the films is enough.
		v, err := s.memo("collection:"+strconv.FormatInt(id, 10), func() (any, error) { return c.Collection(r.Context(), id) })
		if err == nil {
			got := v.(tmdb.Collection)
			if got.Name == "" {
				got.Name = info.Name
			}
			info = got
		} else {
			slog.Info("tmdb: collection unavailable", "id", id, "err", err)
		}
	}
	writeJSON(w, map[string]any{"id": id, "name": info.Name, "overview": info.Overview, "poster": info.Poster,
		"backdrop": info.Backdrop, "titles": items})
}
