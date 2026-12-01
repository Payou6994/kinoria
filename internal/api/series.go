package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"kinoria/internal/play"
	"kinoria/internal/source"
	"kinoria/internal/store"
	"kinoria/internal/tmdb"
)

// episodesTTL : durée pendant laquelle la liste d'épisodes en cache est servie sans redemander le fournisseur.
const episodesTTL = 12 * time.Hour

// seriesTitle vérifie que le titre est une série et qu'une source est configurée.
func (s *Server) seriesTitle(w http.ResponseWriter, r *http.Request) (*store.Title, source.Source, bool) {
	t := s.getTitle(w, r)
	if t == nil {
		return nil, nil, false
	}
	if t.Kind != "series" {
		http.Error(w, "ce titre n'est pas une série", http.StatusBadRequest)
		return nil, nil, false
	}
	src := s.app.Source()
	if src == nil {
		http.Error(w, "aucune source n'est configurée", http.StatusServiceUnavailable)
		return nil, nil, false
	}
	return t, src, true
}

// loadEpisodes renvoie les épisodes d'une série : depuis le cache s'il est récent, sinon redemandés au fournisseur
// (appel lancé par l'ouverture de la série). En cas d'échec, l'ancien cache est servi s'il existe.
func (s *Server) loadEpisodes(ctx context.Context, t *store.Title, src source.Source) ([]source.Episode, error) {
	var cached []source.Episode
	raw, at, err := s.st.Episodes(ctx, t.ID)
	if err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &cached)
	}
	if !at.IsZero() && time.Since(at) < episodesTTL && len(cached) > 0 {
		// Épisodes en cache sans titres (gardés avant que TMDb ne les complète) : complétés une fois.
		if bareEpisodes(cached) && s.tmdbEpisodes(ctx, t, cached) {
			s.saveEpisodes(ctx, t, cached, at)
		}
		return cached, nil
	}
	eps, err := src.Episodes(ctx, t.SourceID)
	if err != nil {
		if len(cached) > 0 {
			return cached, nil
		}
		return nil, err
	}
	if len(eps) > 0 {
		s.tmdbEpisodes(ctx, t, eps)
		s.saveEpisodes(ctx, t, eps, time.Now())
	}
	return eps, nil
}

func (s *Server) saveEpisodes(ctx context.Context, t *store.Title, eps []source.Episode, at time.Time) {
	if b, err := json.Marshal(eps); err == nil {
		_ = s.st.SetEpisodes(ctx, t.ID, string(b), at)
	}
}

// episodeCode reconnaît un titre d'épisode qui n'est qu'un numéro (« S01E01 », « Épisode 3 », « 3 »).
var episodeCode = regexp.MustCompile(`(?i)^\s*(s\d+\s*e\d+|(é|e)pisode\s*\d+|ep?\.?\s*\d+|\d+)\s*$`)

// bareEpisodes : aucun épisode n'a de vrai titre ni de résumé.
func bareEpisodes(eps []source.Episode) bool {
	for _, e := range eps {
		if e.Plot != "" || (e.Name != "" && !episodeCode.MatchString(e.Name)) {
			return false
		}
	}
	return true
}

// tmdbTried : séries dont TMDb a déjà été interrogé pendant cette exécution (pas de nouvel appel à chaque page).
var tmdbTried sync.Map

// tmdbEpisodes complète les épisodes avec TMDb (titre, résumé, image, date, note) quand le fournisseur ne donne qu'un
// numéro. Une saison TMDb par saison du fournisseur ; renvoie vrai si quelque chose a été complété.
func (s *Server) tmdbEpisodes(ctx context.Context, t *store.Title, eps []source.Episode) bool {
	tm := s.app.TMDB()
	if tm == nil || t.TMDBID == "" {
		return false
	}
	if _, done := tmdbTried.LoadOrStore(t.ID, true); done && bareEpisodes(eps) {
		return false
	}
	seasons := map[int]map[int]tmdb.SeasonEpisode{}
	changed := false
	for i := range eps {
		e := &eps[i]
		if e.Season <= 0 || e.Number <= 0 {
			continue
		}
		byNum, ok := seasons[e.Season]
		if !ok {
			if len(seasons) >= 40 {
				break
			}
			byNum = map[int]tmdb.SeasonEpisode{}
			list, err := tm.Season(ctx, t.TMDBID, e.Season)
			if err != nil && !errors.Is(err, tmdb.ErrNotFound) {
				slog.Warn("tmdb : épisodes", "titre", t.Name, "saison", e.Season, "err", err)
			}
			for _, te := range list {
				byNum[te.Number] = te
			}
			seasons[e.Season] = byNum
		}
		te, ok := byNum[e.Number]
		if !ok {
			continue
		}
		if (e.Name == "" || episodeCode.MatchString(e.Name)) && te.Name != "" {
			e.Name, changed = te.Name, true
		}
		if e.Plot == "" && te.Overview != "" {
			e.Plot, changed = te.Overview, true
		}
		if e.Image == "" && te.StillURL() != "" {
			e.Image, changed = te.StillURL(), true
		}
		if e.AirDate == "" && te.AirDate != "" {
			e.AirDate = te.AirDate
		}
		if e.Rating == 0 && te.Rating > 0 {
			e.Rating = te.Rating
		}
		if e.Duration == 0 && te.Runtime > 0 {
			e.Duration = te.Runtime * 60
		}
	}
	return changed
}

// episodes : GET /api/titles/{id}/episodes
func (s *Server) episodes(w http.ResponseWriter, r *http.Request) {
	t, src, ok := s.seriesTitle(w, r)
	if !ok {
		return
	}
	eps, err := s.loadEpisodes(r.Context(), t, src)
	if err != nil {
		fail(w, err)
		return
	}
	out := make([]source.Episode, len(eps))
	for i, e := range eps {
		out[i] = episodeView(t, e)
	}
	writeJSON(w, map[string]any{"episodes": out})
}

// episodeView remplace l'image servie par le fournisseur (adresse à ne pas exposer, souvent en http) par le relais de Kinoria.
func episodeView(t *store.Title, e source.Episode) source.Episode {
	// Image TMDb : chargée directement par le navigateur (comme les affiches) ; celle du fournisseur passe par le relais.
	if e.Image != "" && !strings.HasPrefix(e.Image, "https://image.tmdb.org/") {
		e.Image = fmt.Sprintf("/api/titles/%d/episodes/%d/image", t.ID, e.ID)
	}
	return e
}

// episodeImage : GET /api/titles/{id}/episodes/{eid}/image — vignette relayée depuis la source.
func (s *Server) episodeImage(w http.ResponseWriter, r *http.Request) {
	_, src, ep, _, ok := s.episodeOf(w, r)
	if !ok {
		return
	}
	if ep.Image == "" {
		http.NotFound(w, r)
		return
	}
	resp, err := src.Image(r.Context(), ep.Image)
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
	imageHeaders(w, ct)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 10<<20))
}

// episodeOf retrouve l'épisode demandé ({eid} : id chez la source) et l'épisode suivant (nil pour le dernier).
func (s *Server) episodeOf(w http.ResponseWriter, r *http.Request) (*store.Title, source.Source, *source.Episode, *source.Episode, bool) {
	t, src, ok := s.seriesTitle(w, r)
	if !ok {
		return nil, nil, nil, nil, false
	}
	eid, err := strconv.ParseInt(r.PathValue("eid"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil, nil, nil, nil, false
	}
	eps, err := s.loadEpisodes(r.Context(), t, src)
	if err != nil {
		fail(w, err)
		return nil, nil, nil, nil, false
	}
	for i := range eps {
		if eps[i].ID == eid {
			var next *source.Episode
			if i+1 < len(eps) {
				next = &eps[i+1]
			}
			return t, src, &eps[i], next, true
		}
	}
	http.Error(w, "épisode introuvable", http.StatusNotFound)
	return nil, nil, nil, nil, false
}

func episodeMode(ep *source.Episode) play.Mode {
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
	var nextView *source.Episode
	if next != nil {
		n := episodeView(t, *next)
		nextView = &n
	}
	writeJSON(w, map[string]any{
		"mode": episodeMode(ep), "container": ep.Container, "duration": max(ep.Duration, s.play.Duration(episodeTarget(ep))),
		"title": t, "episode": episodeView(t, *ep), "next": nextView, "tracks": s.tracksOf(episodeTarget(ep)),
	})
}

// episodeTracks : GET /api/titles/{id}/episodes/{eid}/tracks
func (s *Server) episodeTracks(w http.ResponseWriter, r *http.Request) {
	_, _, ep, _, ok := s.episodeOf(w, r)
	if !ok {
		return
	}
	if d := s.play.Duration(episodeTarget(ep)); d > 0 {
		w.Header().Set("X-Duration", strconv.Itoa(d))
	}
	writeJSON(w, s.tracksOf(episodeTarget(ep)))
}

// episodeStream : GET /api/titles/{id}/episodes/{eid}/stream
func (s *Server) episodeStream(w http.ResponseWriter, r *http.Request) {
	w = &sentWriter{ResponseWriter: w}
	t, src, ep, _, ok := s.episodeOf(w, r)
	if !ok {
		return
	}
	// Une seule lecture par série et par utilisateur : passer à l'épisode suivant ne compte pas double.
	label := fmt.Sprintf("la série « %s » (%s)", t.Name, episodeLabel(ep))
	r, done, ok := s.track(w, r, fmt.Sprintf("%d:series:%d", userID(r), t.ID), label,
		store.HistoryEntry{Kind: "series", TitleID: t.ID, Name: t.Name, Detail: episodeLabel(ep)})
	if !ok {
		return
	}
	defer done()
	release, ok := s.lease(w, r, fmt.Sprintf("series:%d", t.ID), label)
	if !ok {
		return
	}
	defer release()
	var err error
	// direct=1 : lecteur natif (Kinoria TV), fichier d'origine sans conversion.
	if episodeMode(ep) == play.Direct || r.URL.Query().Get("direct") == "1" {
		err = play.ServeDirect(w, r, src, episodeTarget(ep))
	} else {
		start, _ := strconv.ParseFloat(r.URL.Query().Get("start"), 64)
		target := episodeTarget(ep)
		audio := s.audioParam(r, target)
		out := s.appleAudio(r, target, audio, source.Tech{})
		w.Header().Set("Kinoria-Audio", out.String())
		err = s.play.ServeRemux(w, r, src, target, max(start, 0), audio, out, subsParam(r, t.ID, ep.ID))
	}
	if err != nil {
		playError(w, err)
	}
}

func episodeTarget(ep *source.Episode) source.Ref {
	return source.Ref{Kind: "episode", ID: ep.UUID, Container: ep.Container}
}

// episodeLabel : « S2E7 » (ou le nom de l'épisode s'il n'a pas de numéro).
func episodeLabel(ep *source.Episode) string {
	if ep.Season > 0 && ep.Number > 0 {
		return fmt.Sprintf("S%dE%d", ep.Season, ep.Number)
	}
	if ep.Name != "" {
		return ep.Name
	}
	return "un épisode"
}
