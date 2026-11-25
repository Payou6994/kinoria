package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"bingarr/internal/dispatcharr"
	"bingarr/internal/play"
	"bingarr/internal/store"
)

// episodesTTL : durée pendant laquelle la liste d'épisodes en cache est servie sans redemander Dispatcharr.
// Dispatcharr ne réinterroge lui-même le fournisseur qu'au-delà de 24 h.
const episodesTTL = 12 * time.Hour

// seriesTitle vérifie que le titre est une série et que Dispatcharr est configuré.
func (s *Server) seriesTitle(w http.ResponseWriter, r *http.Request) (*store.Title, *dispatcharr.Client, bool) {
	t := s.getTitle(w, r)
	if t == nil {
		return nil, nil, false
	}
	if t.Kind != "series" {
		http.Error(w, "ce titre n'est pas une série", http.StatusBadRequest)
		return nil, nil, false
	}
	dc := s.app.Dispatcharr()
	if dc == nil {
		http.Error(w, "Dispatcharr n'est pas configuré", http.StatusServiceUnavailable)
		return nil, nil, false
	}
	return t, dc, true
}

// loadEpisodes renvoie les épisodes d'une série : depuis le cache s'il est récent, sinon redemandés à Dispatcharr
// (appel lancé par l'ouverture de la série). En cas d'échec, l'ancien cache est servi s'il existe.
func (s *Server) loadEpisodes(ctx context.Context, t *store.Title, dc *dispatcharr.Client) ([]dispatcharr.Episode, error) {
	var cached []dispatcharr.Episode
	raw, at, err := s.st.Episodes(ctx, t.ID)
	if err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &cached)
	}
	if !at.IsZero() && time.Since(at) < episodesTTL && len(cached) > 0 {
		return cached, nil
	}
	eps, err := dc.SeriesEpisodes(ctx, t.SourceID)
	if err != nil {
		if len(cached) > 0 {
			return cached, nil
		}
		return nil, err
	}
	if len(eps) > 0 {
		if b, err := json.Marshal(eps); err == nil {
			_ = s.st.SetEpisodes(ctx, t.ID, string(b), time.Now())
		}
	}
	return eps, nil
}

// episodes : GET /api/titles/{id}/episodes
func (s *Server) episodes(w http.ResponseWriter, r *http.Request) {
	t, dc, ok := s.seriesTitle(w, r)
	if !ok {
		return
	}
	eps, err := s.loadEpisodes(r.Context(), t, dc)
	if err != nil {
		fail(w, err)
		return
	}
	out := make([]dispatcharr.Episode, len(eps))
	for i, e := range eps {
		out[i] = episodeView(t, e)
	}
	writeJSON(w, map[string]any{"episodes": out})
}

// episodeView remplace l'image servie par Dispatcharr (adresse du réseau local, souvent en http) par le relais de Bingarr.
func episodeView(t *store.Title, e dispatcharr.Episode) dispatcharr.Episode {
	if e.Image != "" {
		e.Image = fmt.Sprintf("/api/titles/%d/episodes/%d/image", t.ID, e.ID)
	}
	return e
}

// episodeImage : GET /api/titles/{id}/episodes/{eid}/image — vignette relayée depuis Dispatcharr (ou son adresse d'origine).
func (s *Server) episodeImage(w http.ResponseWriter, r *http.Request) {
	_, dc, ep, _, ok := s.episodeOf(w, r)
	if !ok {
		return
	}
	if ep.Image == "" {
		http.NotFound(w, r)
		return
	}
	var resp *http.Response
	var err error
	if dc.Owns(ep.Image) {
		resp, err = dc.OpenURL(r.Context(), ep.Image, "")
	} else {
		req, rerr := http.NewRequestWithContext(r.Context(), http.MethodGet, ep.Image, nil)
		if rerr != nil {
			http.NotFound(w, r)
			return
		}
		resp, err = imageClient.Do(req)
		if err == nil && resp.StatusCode >= 300 {
			resp.Body.Close()
			err = fmt.Errorf("HTTP %d", resp.StatusCode)
		}
	}
	if err != nil {
		http.Error(w, "image indisponible", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "image/") {
		http.Error(w, "image indisponible", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 10<<20))
}

var imageClient = &http.Client{Timeout: 20 * time.Second}

// episodeOf retrouve l'épisode demandé ({eid} : id Dispatcharr) et l'épisode suivant (nil pour le dernier).
func (s *Server) episodeOf(w http.ResponseWriter, r *http.Request) (*store.Title, *dispatcharr.Client, *dispatcharr.Episode, *dispatcharr.Episode, bool) {
	t, dc, ok := s.seriesTitle(w, r)
	if !ok {
		return nil, nil, nil, nil, false
	}
	eid, err := strconv.ParseInt(r.PathValue("eid"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil, nil, nil, nil, false
	}
	eps, err := s.loadEpisodes(r.Context(), t, dc)
	if err != nil {
		fail(w, err)
		return nil, nil, nil, nil, false
	}
	for i := range eps {
		if eps[i].ID == eid {
			var next *dispatcharr.Episode
			if i+1 < len(eps) {
				next = &eps[i+1]
			}
			return t, dc, &eps[i], next, true
		}
	}
	http.Error(w, "épisode introuvable", http.StatusNotFound)
	return nil, nil, nil, nil, false
}

func episodeMode(ep *dispatcharr.Episode) play.Mode {
	if play.DirectContainer(ep.Container) {
		return play.Direct
	}
	return play.Remux
}

// episodePlay : GET /api/titles/{id}/episodes/{eid}/play
func (s *Server) episodePlay(w http.ResponseWriter, r *http.Request) {
	t, _, ep, next, ok := s.episodeOf(w, r)
	if !ok {
		return
	}
	var nextView *dispatcharr.Episode
	if next != nil {
		n := episodeView(t, *next)
		nextView = &n
	}
	writeJSON(w, map[string]any{
		"mode": episodeMode(ep), "container": ep.Container, "duration": ep.Duration,
		"title": t, "episode": episodeView(t, *ep), "next": nextView, "tracks": s.tracksOf(episodeTarget(ep)),
	})
}

// episodeTracks : GET /api/titles/{id}/episodes/{eid}/tracks
func (s *Server) episodeTracks(w http.ResponseWriter, r *http.Request) {
	_, _, ep, _, ok := s.episodeOf(w, r)
	if !ok {
		return
	}
	writeJSON(w, s.tracksOf(episodeTarget(ep)))
}

// episodeStream : GET /api/titles/{id}/episodes/{eid}/stream
func (s *Server) episodeStream(w http.ResponseWriter, r *http.Request) {
	_, dc, ep, _, ok := s.episodeOf(w, r)
	if !ok {
		return
	}
	var err error
	if episodeMode(ep) == play.Direct {
		err = play.ServeDirect(w, r, dc, episodeTarget(ep))
	} else {
		start, _ := strconv.ParseFloat(r.URL.Query().Get("start"), 64)
		err = s.play.ServeRemux(w, r, dc, episodeTarget(ep), max(start, 0), s.audioParam(r, episodeTarget(ep)))
	}
	if err != nil {
		playError(w, err)
	}
}

func episodeTarget(ep *dispatcharr.Episode) dispatcharr.Target {
	return dispatcharr.Target{Kind: "episode", UUID: ep.UUID}
}
