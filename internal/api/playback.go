package api

import (
	"errors"
	"net/http"
	"strconv"

	"bingarr/internal/dispatcharr"
	"bingarr/internal/play"
	"bingarr/internal/store"
)

// playable vérifie que le titre existe, est un film et que Dispatcharr est configuré.
func (s *Server) playable(w http.ResponseWriter, r *http.Request) (*store.Title, *dispatcharr.Client, bool) {
	t := s.getTitle(w, r)
	if t == nil {
		return nil, nil, false
	}
	if t.Kind != "movie" {
		http.Error(w, "la lecture des séries arrive avec les épisodes", http.StatusNotImplemented)
		return nil, nil, false
	}
	if t.UUID == "" {
		http.Error(w, "ce titre n'a pas d'identifiant Dispatcharr", http.StatusConflict)
		return nil, nil, false
	}
	dc := s.app.Dispatcharr()
	if dc == nil {
		http.Error(w, "Dispatcharr n'est pas configuré", http.StatusServiceUnavailable)
		return nil, nil, false
	}
	return t, dc, true
}

func playError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, dispatcharr.ErrBusy):
		http.Error(w, "Les connexions de l'abonnement sont toutes utilisées (lecture ou TV en cours). Réessayez quand l'une d'elles se libère.", http.StatusConflict)
	case errors.Is(err, play.ErrNoFFmpeg):
		http.Error(w, err.Error(), http.StatusNotImplemented)
	default:
		fail(w, err)
	}
}

func (s *Server) playInfo(w http.ResponseWriter, r *http.Request) {
	t, dc, ok := s.playable(w, r)
	if !ok {
		return
	}
	info, err := s.play.Probe(r.Context(), dc, t.UUID, t.SourceID)
	if err != nil {
		playError(w, err)
		return
	}
	writeJSON(w, map[string]any{"mode": info.Mode, "container": info.Container, "duration": t.Duration, "title": t})
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	t, dc, ok := s.playable(w, r)
	if !ok {
		return
	}
	info, err := s.play.Probe(r.Context(), dc, t.UUID, t.SourceID)
	if err != nil {
		playError(w, err)
		return
	}
	if info.Mode == play.Direct {
		err = play.ServeDirect(w, r, dc, t.UUID)
	} else {
		start, _ := strconv.ParseFloat(r.URL.Query().Get("start"), 64)
		err = play.ServeRemux(w, r, dc, t.UUID, max(start, 0))
	}
	if err != nil {
		playError(w, err)
	}
}
