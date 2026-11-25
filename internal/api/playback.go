package api

import (
	"context"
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
	case errors.As(err, new(errNoTranscode)):
		http.Error(w, err.Error(), http.StatusNotImplemented)
	case errors.Is(err, play.ErrNoFFmpeg):
		http.Error(w, err.Error(), http.StatusNotImplemented)
	default:
		fail(w, err)
	}
}

// errNoTranscode : le navigateur ne lit pas le HEVC et le serveur ne peut pas le transcoder.
type errNoTranscode struct{ reason string }

func (e errNoTranscode) Error() string {
	msg := "Ce navigateur ne lit pas la vidéo HEVC de ce film et le transcodage matériel n'est pas disponible sur le serveur."
	if e.reason != "" {
		msg += " (" + e.reason + ")"
	}
	return msg + " Essayez Safari, Edge ou Chrome sous Windows."
}

// plan choisit le mode de lecture : direct ou remux selon le conteneur, transcodage si le navigateur a signalé
// (?hevc=0) qu'il ne lit pas le HEVC et que la vidéo du film en est.
// La source (version) vient de ?source= ou du choix par défaut (sources.go).
func (s *Server) plan(r *http.Request, t *store.Title, dc *dispatcharr.Client) (play.Info, dispatcharr.Tech, dispatcharr.Target, error) {
	src, known := s.pickSource(r, t, dc)
	target := movieTarget(t, src, known)
	var info play.Info
	var tc dispatcharr.Tech
	if known {
		info = play.Info{Mode: play.Remux, Container: src.Extension}
		if play.DirectContainer(src.Extension) {
			info.Mode = play.Direct
		}
		tc = src.Tech.Clean()
	} else {
		var err error
		if info, err = s.play.Probe(r.Context(), dc, t.UUID, t.SourceID); err != nil {
			return info, tc, target, err
		}
	}
	if tc.VideoCodec == "" {
		// Fiche générale du film (source choisie par Dispatcharr) : durée et codec à défaut de mieux.
		if gen, ok := s.loadTech(r.Context(), t, dc, false); ok {
			if tc.Duration == 0 {
				tc.Duration = gen.Duration
			}
			if !known {
				tc = gen
			}
		}
	}
	if r.URL.Query().Get("hevc") == "0" {
		if tc.VideoCodec == "" {
			// Fiche pas encore en cache : on la demande (lecture lancée par l'utilisateur).
			tc, _ = s.loadTech(r.Context(), t, dc, true)
		}
		if tc.VideoCodec == "hevc" {
			hw := s.hardware()
			if !hw.Available {
				return info, tc, target, errNoTranscode{hw.Message}
			}
			info.Mode = play.Transcode
		}
	}
	return info, tc, target, nil
}

func (s *Server) playInfo(w http.ResponseWriter, r *http.Request) {
	t, dc, ok := s.playable(w, r)
	if !ok {
		return
	}
	info, tc, target, err := s.plan(r, t, dc)
	if err != nil {
		playError(w, err)
		return
	}
	duration := t.Duration
	if duration == 0 {
		// Durée absente du catalogue : on prend celle de la fiche technique.
		duration = tc.Duration
	}
	// Qualité affichée : celle déduite pour la version lue (la fiche du fournisseur est parfois fausse).
	res, hdr := resolution(tc.Width, tc.Height), tc.HDR
	if src, ok := s.pickSource(r, t, dc); ok {
		v := describe(src)
		res, hdr = v.Resolution, v.HDR
	}
	writeJSON(w, map[string]any{"mode": info.Mode, "container": info.Container, "duration": duration, "title": t,
		"tracks": s.tracksOf(target), "resolution": res, "hdr": hdr})
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	t, dc, ok := s.playable(w, r)
	if !ok {
		return
	}
	info, tc, target, err := s.plan(r, t, dc)
	if err != nil {
		playError(w, err)
		return
	}
	start, _ := strconv.ParseFloat(r.URL.Query().Get("start"), 64)
	start = max(start, 0)
	switch info.Mode {
	case play.Direct:
		err = play.ServeDirect(w, r, dc, target)
	case play.Transcode:
		err = s.play.ServeTranscode(w, r, dc, target, s.hardware().Device, start,
			play.TranscodeOpts{Width: tc.Width, Height: tc.Height, HDR: tc.HDR != "", Audio: s.audioParam(r, target)})
	default:
		err = s.play.ServeRemux(w, r, dc, target, start, s.audioParam(r, target))
	}
	if err != nil {
		playError(w, err)
	}
}

// loadTech lit la fiche technique en cache ; avec fetch, la demande à Dispatcharr si besoin et l'enregistre.
// Sans fetch, aucun appel n'est fait (la fiche déclenche un appel au fournisseur).
func (s *Server) loadTech(ctx context.Context, t *store.Title, dc *dispatcharr.Client, fetch bool) (dispatcharr.Tech, bool) {
	var tc dispatcharr.Tech
	if raw, err := s.st.Tech(ctx, t.ID); err == nil && raw != "" && json.Unmarshal([]byte(raw), &tc) == nil {
		return tc.Clean(), true
	}
	if !fetch {
		return tc, false
	}
	tc, err := dc.MovieTech(ctx, t.SourceID)
	if err != nil || tc.Container == "" {
		return dispatcharr.Tech{}, false
	}
	if b, err := json.Marshal(tc); err == nil {
		_ = s.st.SetTech(ctx, t.ID, string(b))
	}
	return tc, true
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
	if tc, ok := s.loadTech(r.Context(), t, dc, true); ok {
		writeJSON(w, s.techView(tc))
		return
	}
	// Fiche indisponible : on se contente du format connu de Dispatcharr, sans l'enregistrer.
	info, err := s.play.Probe(r.Context(), dc, t.UUID, t.SourceID)
	if err != nil {
		playError(w, err)
		return
	}
	writeJSON(w, s.techView(dispatcharr.Tech{Container: info.Container}))
}

func (s *Server) techView(tc dispatcharr.Tech) techView {
	v := techView{Tech: tc, Resolution: resolution(tc.Width, tc.Height), Mode: play.Remux}
	if play.DirectContainer(tc.Container) {
		v.Mode = play.Direct
	}
	return v
}

// tracksOf renvoie les pistes connues d'un fichier (jamais nil, pour un JSON stable).
func (s *Server) tracksOf(target dispatcharr.Target) []play.Track {
	if t := s.play.Tracks(target); t != nil {
		return t
	}
	return []play.Track{}
}

// audioParam lit ?audio=N (index de piste audio). Un index inconnu ou hors des pistes connues revient à la première.
func (s *Server) audioParam(r *http.Request, target dispatcharr.Target) int {
	n, err := strconv.Atoi(r.URL.Query().Get("audio"))
	if err != nil || n < 0 {
		return 0
	}
	if count := s.play.AudioCount(target); count > 0 && n >= count {
		return 0
	}
	return n
}

// movieTracks : GET /api/titles/{id}/tracks — pistes du film, connues après le démarrage d'une conversion.
func (s *Server) movieTracks(w http.ResponseWriter, r *http.Request) {
	t, dc, ok := s.playable(w, r)
	if !ok {
		return
	}
	src, known := s.pickSource(r, t, dc)
	writeJSON(w, s.tracksOf(movieTarget(t, src, known)))
}
