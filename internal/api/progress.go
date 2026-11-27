package api

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"

	"kinoria/internal/source"
	"kinoria/internal/store"
)

// continueSize : nombre maximal de titres dans la rangée « Reprendre ».
const continueSize = 20

// titleOf lit le titre {id} ; 404 s'il n'existe pas.
func (s *Server) titleOf(w http.ResponseWriter, r *http.Request) (*store.Title, bool) {
	id, ok := pathID(r, "id")
	if !ok {
		http.Error(w, "id invalide", http.StatusBadRequest)
		return nil, false
	}
	t, err := s.st.Get(r.Context(), id)
	if err != nil {
		fail(w, err)
		return nil, false
	}
	if t == nil {
		http.NotFound(w, r)
		return nil, false
	}
	return t, true
}

// saveProgress : PUT /api/profiles/{pid}/progress/{id} — position de lecture envoyée par le lecteur
// ({"episode": id de l'épisode pour une série, "position": s, "duration": s}).
func (s *Server) saveProgress(w http.ResponseWriter, r *http.Request) {
	pid, ok := s.ownedProfile(w, r)
	if !ok {
		return
	}
	t, ok := s.titleOf(w, r)
	if !ok {
		return
	}
	var in struct {
		Episode  int64   `json:"episode"`
		Position float64 `json:"position"`
		Duration float64 `json:"duration"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if (t.Kind == "series") != (in.Episode > 0) || math.IsNaN(in.Position) || math.IsNaN(in.Duration) || in.Position > 1e6 || in.Duration > 1e6 {
		http.Error(w, "position invalide", http.StatusBadRequest)
		return
	}
	key := ""
	if in.Episode > 0 {
		key = strconv.FormatInt(in.Episode, 10)
	}
	if err := s.st.SaveProgress(r.Context(), pid, t.ID, key, int(in.Position), int(in.Duration)); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// titleProgress : GET /api/profiles/{pid}/progress/{id} — positions du profil dans un film ou les épisodes d'une série.
func (s *Server) titleProgress(w http.ResponseWriter, r *http.Request) {
	pid, ok := s.ownedProfile(w, r)
	if !ok {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		http.Error(w, "id invalide", http.StatusBadRequest)
		return
	}
	ps, err := s.st.TitleProgress(r.Context(), pid, id)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, ps)
}

// forgetProgress : DELETE /api/profiles/{pid}/progress/{id} — retire le titre de « Reprendre ».
func (s *Server) forgetProgress(w http.ResponseWriter, r *http.Request) {
	pid, ok := s.ownedProfile(w, r)
	if !ok {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		http.Error(w, "id invalide", http.StatusBadRequest)
		return
	}
	if err := s.st.DeleteProgress(r.Context(), pid, id); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// resumeItem : une vignette de « Reprendre » — le film ou l'épisode à lancer, et où.
type resumeItem struct {
	Title    store.Title     `json:"title"`
	Episode  *source.Episode `json:"episode,omitempty"`
	Position int             `json:"position"`
	Duration int             `json:"duration"`
}

// continueWatching : GET /api/profiles/{pid}/continue — films commencés et non finis, séries en cours. Pour une série
// dont le dernier épisode regardé est fini, l'épisode suivant est proposé (pris dans le cache des épisodes : aucun
// appel au fournisseur) ; la série disparaît une fois le dernier épisode vu.
func (s *Server) continueWatching(w http.ResponseWriter, r *http.Request) {
	pid, ok := s.ownedProfile(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	latest, err := s.st.LatestProgress(ctx, pid, 3*continueSize)
	if err != nil {
		fail(w, err)
		return
	}
	ids := make([]int64, len(latest))
	for i, p := range latest {
		ids[i] = p.TitleID
	}
	titles, err := s.st.GetMany(ctx, ids)
	if err != nil {
		fail(w, err)
		return
	}
	titles = s.viewer(r).filter(titles)
	s.markNew(ctx, titles)
	byID := make(map[int64]store.Title, len(titles))
	for _, t := range titles {
		byID[t.ID] = t
	}
	out := []resumeItem{}
	for _, p := range latest {
		t, ok := byID[p.TitleID]
		if !ok || len(out) >= continueSize {
			continue
		}
		if t.Kind == "movie" {
			if !p.Finished && p.Position >= store.MinResume {
				out = append(out, resumeItem{Title: t, Position: p.Position, Duration: p.Duration})
			}
			continue
		}
		eps := s.cachedEpisodes(r, &t)
		i := episodeIndex(eps, p.Episode)
		switch {
		case i < 0:
			continue
		case !p.Finished:
			e := episodeView(&t, eps[i])
			out = append(out, resumeItem{Title: t, Episode: &e, Position: p.Position, Duration: p.Duration})
		case i+1 < len(eps):
			e := episodeView(&t, eps[i+1])
			out = append(out, resumeItem{Title: t, Episode: &e, Duration: e.Duration})
		}
	}
	writeJSON(w, out)
}

// cachedEpisodes lit les épisodes en cache d'une série, sans appel au fournisseur.
func (s *Server) cachedEpisodes(r *http.Request, t *store.Title) []source.Episode {
	raw, _, err := s.st.Episodes(r.Context(), t.ID)
	if err != nil || raw == "" {
		return nil
	}
	var eps []source.Episode
	_ = json.Unmarshal([]byte(raw), &eps)
	return eps
}

func episodeIndex(eps []source.Episode, key string) int {
	id, err := strconv.ParseInt(key, 10, 64)
	if err != nil {
		return -1
	}
	for i, e := range eps {
		if e.ID == id {
			return i
		}
	}
	return -1
}

// watchedIDs : GET /api/profiles/{pid}/watched — titres vus par le profil (marqueurs des vignettes).
func (s *Server) watchedIDs(w http.ResponseWriter, r *http.Request) {
	pid, ok := s.ownedProfile(w, r)
	if !ok {
		return
	}
	ids, err := s.st.WatchedTitles(r.Context(), pid)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, ids)
}

// setWatched : PUT (vu) ou DELETE (pas vu) /api/profiles/{pid}/watched/{id}[?episode=…|?season=…].
// Film : le film. Série : un épisode, une saison, ou toute la série (épisodes en cache, aucun appel au fournisseur).
func (s *Server) setWatched(watched bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pid, ok := s.ownedProfile(w, r)
		if !ok {
			return
		}
		t, ok := s.titleOf(w, r)
		if !ok {
			return
		}
		q := r.URL.Query()
		whole := q.Get("episode") == "" && q.Get("season") == ""
		keys, durations := []string{""}, []int{t.Duration}
		if t.Kind == "series" && (watched || !whole) {
			var err error
			if keys, durations, err = s.episodeKeys(r, t); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
		}
		var err error
		if watched {
			err = s.st.MarkWatched(r.Context(), pid, t.ID, keys, durations)
		} else {
			if t.Kind == "movie" || whole {
				keys = nil // tout le titre
			}
			err = s.st.Unwatch(r.Context(), pid, t.ID, keys)
		}
		if err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// episodeKeys choisit les épisodes visés (?episode=id, ?season=n, sinon tous), dans l'ordre de la série.
func (s *Server) episodeKeys(r *http.Request, t *store.Title) ([]string, []int, error) {
	eps := s.cachedEpisodes(r, t)
	if len(eps) == 0 {
		return nil, nil, errors.New("épisodes inconnus : ouvrez la série pour les charger")
	}
	q := r.URL.Query()
	ep, _ := strconv.ParseInt(q.Get("episode"), 10, 64)
	season, err := strconv.Atoi(q.Get("season"))
	bySeason := err == nil
	var keys []string
	var durations []int
	for _, e := range eps {
		if (ep > 0 && e.ID != ep) || (ep == 0 && bySeason && e.Season != season) {
			continue
		}
		keys = append(keys, strconv.FormatInt(e.ID, 10))
		durations = append(durations, e.Duration)
	}
	if len(keys) == 0 {
		return nil, nil, errors.New("épisode inconnu")
	}
	return keys, durations, nil
}
