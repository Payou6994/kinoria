package api

import (
	"encoding/json"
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
	duration := t.Duration
	if duration == 0 {
		// Durée absente du catalogue : on prend celle de la fiche technique si elle est déjà en cache.
		var tc dispatcharr.Tech
		if raw, err := s.st.Tech(r.Context(), t.ID); err == nil && raw != "" && json.Unmarshal([]byte(raw), &tc) == nil {
			duration = tc.Duration
		}
	}
	writeJSON(w, map[string]any{"mode": info.Mode, "container": info.Container, "duration": duration, "title": t})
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
		err = s.play.ServeRemux(w, r, dc, t.UUID, max(start, 0))
	}
	if err != nil {
		playError(w, err)
	}
}

type techView struct {
	dispatcharr.Tech
	Resolution string    `json:"resolution,omitempty"`
	Mode       play.Mode `json:"mode"`
}

// resolution donne l'appellation usuelle d'une définition (4K, 1080p, 720p, SD).
func resolution(w, h int) string {
	switch {
	case w == 0 && h == 0:
		return ""
	case w >= 3200 || h >= 1800:
		return "4K"
	case w >= 1600 || h >= 900:
		return "1080p"
	case w >= 1100 || h >= 600:
		return "720p"
	}
	return "SD"
}

// tech renvoie la fiche technique d'un film : en cache, sinon demandée une fois à Dispatcharr puis enregistrée.
func (s *Server) tech(w http.ResponseWriter, r *http.Request) {
	t, dc, ok := s.playable(w, r)
	if !ok {
		return
	}
	var tc dispatcharr.Tech
	if raw, err := s.st.Tech(r.Context(), t.ID); err == nil && raw != "" && json.Unmarshal([]byte(raw), &tc) == nil {
		writeJSON(w, s.techView(tc))
		return
	}
	tc, err := dc.MovieTech(r.Context(), t.SourceID)
	if err != nil || tc.Container == "" {
		// Fiche indisponible : on se contente du format connu de Dispatcharr, sans l'enregistrer.
		info, perr := s.play.Probe(r.Context(), dc, t.UUID, t.SourceID)
		if perr != nil {
			playError(w, perr)
			return
		}
		tc.Container = info.Container
		writeJSON(w, s.techView(tc))
		return
	}
	if b, err := json.Marshal(tc); err == nil {
		_ = s.st.SetTech(r.Context(), t.ID, string(b))
	}
	writeJSON(w, s.techView(tc))
}

func (s *Server) techView(tc dispatcharr.Tech) techView {
	v := techView{Tech: tc, Resolution: resolution(tc.Width, tc.Height), Mode: play.Remux}
	if play.DirectContainer(tc.Container) {
		v.Mode = play.Direct
	}
	return v
}
