package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"kinoria/internal/catalog"
	"kinoria/internal/play"
	"kinoria/internal/source"
	"kinoria/internal/store"
)

// playable vérifie que le titre existe, est un film et qu'une source est configurée.
func (s *Server) playable(w http.ResponseWriter, r *http.Request) (*store.Title, source.Source, bool) {
	t := s.getTitle(w, r)
	if t == nil {
		return nil, nil, false
	}
	if t.Kind != "movie" {
		http.Error(w, "la lecture des séries arrive avec les épisodes", http.StatusNotImplemented)
		return nil, nil, false
	}
	src := s.app.Source()
	if src == nil {
		http.Error(w, "aucune source n'est configurée", http.StatusServiceUnavailable)
		return nil, nil, false
	}
	return t, src, true
}

// sentWriter retient si la réponse a commencé : une erreur survenue ensuite ne s'écrit plus dans le corps,
// où elle se mêlerait aux octets du film (les lecteurs natifs y voient un fichier qui change sous leurs yeux).
type sentWriter struct {
	http.ResponseWriter
	sent  bool
	admin bool // compte administrateur : voit la raison technique d'un échec de conversion
}

func (w *sentWriter) WriteHeader(code int) {
	w.sent = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *sentWriter) Write(p []byte) (int, error) {
	w.sent = true
	return w.ResponseWriter.Write(p)
}

// Unwrap laisse http.ResponseController atteindre la connexion (vidage, délais).
func (w *sentWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func playError(w http.ResponseWriter, err error) {
	// Conversion arrêtée par ffmpeg : sa raison, pour un administrateur (voir sentWriter.admin).
	var fe *play.FFmpegError
	if sw, ok := w.(*sentWriter); ok && !sw.sent && sw.admin && errors.As(err, &fe) && fe.Reason != "" {
		slog.Error("api", "err", err)
		http.Error(w, "La conversion a échoué : "+fe.Reason, http.StatusInternalServerError)
		return
	}
	if sw, ok := w.(*sentWriter); ok && sw.sent {
		if !errors.Is(err, context.Canceled) {
			slog.Warn("lecture interrompue après le début de la réponse", "err", err)
		}
		return
	}
	switch {
	case errors.Is(err, source.ErrBusy):
		http.Error(w, "Les connexions de l'abonnement sont toutes utilisées (lecture ou TV en cours). Réessayez quand l'une d'elles se libère.", http.StatusConflict)
	case errors.As(err, new(errNoTranscode)):
		http.Error(w, err.Error(), http.StatusNotImplemented)
	case errors.Is(err, play.ErrNoFFmpeg):
		http.Error(w, err.Error(), http.StatusNotImplemented)
	case errors.As(err, new(source.Unavailable)):
		http.Error(w, err.Error(), http.StatusBadGateway)
	default:
		fail(w, err)
	}
}

// errNoTranscode : le navigateur ne lit pas le HEVC et le serveur ne peut pas le transcoder.
type errNoTranscode struct{ reason, advice string }

// hevcAdvice : quoi faire quand ce navigateur ne lit pas le HEVC, selon l'appareil (identifiant du navigateur).
func hevcAdvice(ua string) string {
	switch {
	case strings.Contains(ua, "Firefox"):
		return "Firefox ne lit pas le HEVC : essayez Edge, Chrome ou Safari."
	case strings.Contains(ua, "Android"):
		return "Essayez l'application Kinoria TV, ou un navigateur récent (Chrome à jour)."
	case strings.Contains(ua, "Linux"):
		return "Les navigateurs sous Linux lisent rarement le HEVC : essayez l'application Kinoria TV ou un appareil Apple."
	case strings.Contains(ua, "Windows"):
		return "Essayez Edge, ou Chrome à jour (avec le décodage matériel du HEVC)."
	}
	return "Essayez Safari, Edge ou Chrome à jour."
}

func (e errNoTranscode) Error() string {
	msg := "Ce navigateur ne lit pas la vidéo HEVC de ce film et le transcodage matériel n'est pas disponible sur le serveur."
	if e.reason != "" {
		msg += " (" + e.reason + ")"
	}
	return msg + " " + e.advice
}

// browserAudio : sons que tous les navigateurs lisent dans un MP4.
var browserAudio = map[string]bool{"aac": true, "mp3": true, "opus": true, "flac": true}

// plan choisit le mode de lecture : direct ou remux selon le conteneur, transcodage si le navigateur a signalé
// (?hevc=0) qu'il ne lit pas le HEVC et que la vidéo du film en est.
// La source (version) vient de ?source= ou du choix par défaut (sources.go).
func (s *Server) plan(r *http.Request, t *store.Title, src source.Source) (play.Info, source.Tech, source.Ref, error) {
	ver, known := s.pickSource(r, t, src)
	target := movieTarget(src, t, ver, known)
	var info play.Info
	var tc source.Tech
	if r.URL.Query().Get("direct") == "1" {
		// Lecteur natif (Kinoria TV) : il lit le fichier d'origine lui-même, sans conversion.
		return play.Info{Mode: play.Direct, Container: ver.Container}, ver.Tech.Clean(), target, nil
	}
	if known {
		info = play.Info{Mode: play.Remux, Container: ver.Container}
		if play.DirectContainer(ver.Container) {
			info.Mode = play.Direct
		}
		tc = ver.Tech.Clean()
	} else {
		var err error
		if info, err = s.play.Probe(r.Context(), src, t.UUID, t.SourceID); err != nil {
			return info, tc, target, err
		}
	}
	if tc.VideoCodec == "" {
		// Fiche générale du film (version choisie par la source) : durée et codec à défaut de mieux.
		if gen, ok := s.loadTech(r.Context(), t, src, false); ok {
			if tc.Duration == 0 {
				tc.Duration = gen.Duration
			}
			if !known {
				tc = gen
			}
		}
	}
	if info.Mode == play.Direct && r.URL.Query().Get("ac3") == "0" {
		// Le navigateur ne lit pas le son Dolby (Chrome, Firefox) : un MP4 au son AC3, E-AC3, DTS ou TrueHD lu tel quel
		// montrerait l'image sans le son. On le convertit (vidéo recopiée, son en AAC).
		if tc.AudioCodec == "" {
			tc, _ = s.loadTech(r.Context(), t, src, true)
		}
		if !browserAudio[tc.AudioCodec] && tc.AudioCodec != "" {
			info.Mode = play.Remux
		}
	}
	if r.URL.Query().Get("hevc") == "0" {
		if tc.VideoCodec == "" {
			// Fiche pas encore en cache : on la demande (lecture lancée par l'utilisateur).
			tc, _ = s.loadTech(r.Context(), t, src, true)
		}
		if tc.VideoCodec == "hevc" {
			hw := s.hardware()
			if !hw.Available {
				return info, tc, target, errNoTranscode{hw.Message, hevcAdvice(r.UserAgent())}
			}
			info.Mode = play.Transcode
		}
	}
	return info, tc, target, nil
}

func (s *Server) playInfo(w http.ResponseWriter, r *http.Request) {
	t, src, ok := s.playable(w, r)
	if !ok {
		return
	}
	info, tc, target, err := s.plan(r, t, src)
	if err != nil {
		playError(w, err)
		return
	}
	duration := t.Duration
	if duration == 0 {
		// Durée absente du catalogue : celle de la fiche technique, sinon celle annoncée par ffmpeg.
		duration = tc.Duration
	}
	if duration == 0 {
		duration = s.play.Duration(target)
	}
	// Qualité affichée : celle déduite pour la version lue (la fiche du fournisseur est parfois fausse).
	res, hdr := resolution(tc.Width, tc.Height), tc.HDR
	if ver, ok := s.pickSource(r, t, src); ok {
		v := describe(ver, s.versionRules())
		res, hdr = v.Resolution, v.HDR
	}
	// tonemapOff : HDR que le GPU n'a pas su convertir lors d'une conversion précédente (couleurs délavées).
	writeJSON(w, map[string]any{"mode": info.Mode, "container": info.Container, "duration": duration, "title": t, "tonemapOff": info.Mode == play.Transcode && hdr != "" && s.play.TonemapFailed(target),
		"tracks": s.tracksOf(target), "resolution": res, "hdr": hdr})
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	w = &sentWriter{ResponseWriter: w, admin: isAdmin(r)}
	t, src, ok := s.playable(w, r)
	if !ok {
		return
	}
	label := fmt.Sprintf("le film « %s »", t.Name)
	r, done, ok := s.track(w, r, fmt.Sprintf("%d:movie:%d", userID(r), t.ID), label, store.HistoryEntry{Kind: "movie", TitleID: t.ID, Name: t.Name})
	if !ok {
		return
	}
	defer done()
	// Une source occupée ou qui refuse le flux : bascule sur le même film chez une autre source (failover.go).
	tried := map[int64]bool{}
	for {
		info, tc, target, err := s.plan(r, t, src)
		if err != nil {
			playError(w, err)
			return
		}
		sid := refSource(target)
		release, msg, busy := s.tryLease(r, fmt.Sprintf("movie:%d", t.ID), label, sid)
		if release == nil {
			tried[sid] = true
			if alt, ok := s.alternative(r, t, src, tried); busy && ok {
				r = withSource(r, alt)
				continue
			}
			http.Error(w, msg, http.StatusConflict)
			return
		}
		err = s.serveMovie(w, r, t, src, info, tc, target)
		release()
		if errors.Is(err, source.ErrBusy) && !started(w) {
			tried[sid] = true
			if alt, ok := s.alternative(r, t, src, tried); ok {
				r = withSource(r, alt)
				continue
			}
		}
		if err != nil {
			playError(w, err)
		}
		return
	}
}

// serveMovie lit un film selon le mode choisi (direct, conversion, transcodage).
func (s *Server) serveMovie(w http.ResponseWriter, r *http.Request, t *store.Title, src source.Source, info play.Info, tc source.Tech, target source.Ref) error {
	start, _ := strconv.ParseFloat(r.URL.Query().Get("start"), 64)
	start = max(start, 0)
	switch info.Mode {
	case play.Direct:
		return play.ServeDirect(w, r, src, target)
	case play.Transcode:
		audio := s.audioParam(r, target)
		out := s.appleAudio(r, target, audio, tc)
		w.Header().Set("Kinoria-Audio", out.String())
		return s.play.ServeTranscode(w, r, src, target, s.hardware().Device, start,
			play.TranscodeOpts{Width: tc.Width, Height: tc.Height, HDR: tc.HDR != "", Audio: audio, AudioOut: out, FPS: fps(tc.FrameRate)}, subsParam(r, t.ID, 0))
	default:
		audio := s.audioParam(r, target)
		out := s.appleAudio(r, target, audio, tc)
		w.Header().Set("Kinoria-Audio", out.String()) // traitement du son, repris par la session HLS (libellé)
		setBitrate(w, tc.Bitrate)
		return s.play.ServeRemux(w, r, src, target, start, audio, out, subsParam(r, t.ID, 0))
	}
}

// fps lit une cadence de la fiche technique (« 23,976 », « 25 ») ; 0 si elle est illisible.
func fps(s string) float64 {
	v, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
	if err != nil || v <= 0 || v > 300 {
		return 0
	}
	return v
}

// setBitrate annonce le débit du fichier (kb/s, fiche technique) à la session HLS, qui en tire le BANDWIDTH de sa
// liste maître ; rien si le débit est inconnu.
func setBitrate(w http.ResponseWriter, kbps int) {
	if kbps > 0 {
		w.Header().Set("Kinoria-Bitrate", strconv.Itoa(kbps))
	}
}

// loadTech lit la fiche technique en cache ; avec fetch, la demande à la source si besoin et l'enregistre.
// Sans fetch, aucun appel n'est fait (la fiche déclenche un appel au fournisseur).
func (s *Server) loadTech(ctx context.Context, t *store.Title, src source.Source, fetch bool) (source.Tech, bool) {
	var tc source.Tech
	if raw, err := s.st.Tech(ctx, t.ID); err == nil && raw != "" && json.Unmarshal([]byte(raw), &tc) == nil {
		return tc.Clean(), true
	}
	if !fetch {
		return tc, false
	}
	tc, err := src.Tech(ctx, t.SourceID, 0)
	if err != nil || tc.Container == "" {
		return source.Tech{}, false
	}
	if b, err := json.Marshal(tc); err == nil {
		_ = s.st.SetTech(ctx, t.ID, string(b))
		_ = s.st.RefreshQuality(ctx, t.ID, catalog.StreamQuality)
	}
	return tc, true
}

type techView struct {
	source.Tech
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

// tech renvoie la fiche technique d'un film : en cache, sinon demandée une fois à la source puis enregistrée.
func (s *Server) tech(w http.ResponseWriter, r *http.Request) {
	t, src, ok := s.playable(w, r)
	if !ok {
		return
	}
	// Fiche de la version lue : celle précisée (?source=), sinon celle que l'appareil lit par défaut (?best=1, ?caps=).
	if ver, ok := s.pickSource(r, t, src); ok && ver.ID != t.SourceID {
		tc := ver.Tech.Clean()
		if !ver.HasTech || tc.Container == "" {
			// Pas de fiche pour cette version : son format seulement, plutôt que la fiche d'une autre version.
			tc = source.Tech{Container: ver.Container}
		}
		writeJSON(w, s.techView(tc))
		return
	}
	if tc, ok := s.loadTech(r.Context(), t, src, true); ok {
		writeJSON(w, s.techView(tc))
		return
	}
	// Fiche indisponible : on se contente du format connu de la source, sans l'enregistrer.
	info, err := s.play.Probe(r.Context(), src, t.UUID, t.SourceID)
	if err != nil {
		playError(w, err)
		return
	}
	writeJSON(w, s.techView(source.Tech{Container: info.Container}))
}

func (s *Server) techView(tc source.Tech) techView {
	v := techView{Tech: tc, Resolution: resolution(tc.Width, tc.Height), Mode: play.Remux}
	if play.DirectContainer(tc.Container) {
		v.Mode = play.Direct
	}
	return v
}

// tracksOf renvoie les pistes connues d'un fichier (jamais nil, pour un JSON stable).
func (s *Server) tracksOf(target source.Ref) []play.Track {
	if t := s.play.Tracks(target); t != nil {
		return t
	}
	return []play.Track{}
}

// audioParam lit ?audio=N (index de piste audio). Un index inconnu ou hors des pistes connues revient à la première.
func (s *Server) audioParam(r *http.Request, target source.Ref) int {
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
	t, src, ok := s.playable(w, r)
	if !ok {
		return
	}
	ver, known := s.pickSource(r, t, src)
	target := movieTarget(src, t, ver, known)
	if d := s.play.Duration(target); d > 0 {
		w.Header().Set("X-Duration", strconv.Itoa(d))
	}
	writeJSON(w, s.tracksOf(target))
}

// appleAudio choisit le son d'une conversion. Safari et l'application iOS (session HLS, hlsaudio=1) : AC3 et E-AC3
// recopiés (5.1 et Atmos gardés), autre son multicanal (DTS, TrueHD…) en E-AC3 5.1. Les autres navigateurs ne lisent
// que l'AAC : AAC 5.1 pour un son multicanal (tous le lisent), sinon AAC stéréo. La piste est décrite par les pistes
// connues du fichier, à défaut par sa fiche technique (première piste).
func (s *Server) appleAudio(r *http.Request, target source.Ref, index int, tc source.Tech) play.AudioOut {
	codec, multi := "", false
	for _, t := range s.play.Tracks(target) {
		if t.Kind == "audio" && t.Index == index {
			codec, multi = t.Codec, multichannel(t.Channels)
		}
	}
	if codec == "" && index == 0 {
		codec, multi = tc.AudioCodec, tc.Channels > 2
	}
	if r.URL.Query().Get("hlsaudio") != "1" {
		if multi {
			return play.AudioAAC51
		}
		return play.AudioAAC
	}
	switch {
	case codec == "ac3" || codec == "eac3":
		return play.AudioCopy
	case multi:
		return play.AudioSurround
	}
	return play.AudioAAC
}

// multichannel indique si une disposition de canaux décrite par ffmpeg (« 5.1(side) », « stereo », « 6 channels »)
// compte plus de deux canaux.
func multichannel(layout string) bool {
	switch {
	case layout == "", layout == "mono", layout == "stereo", strings.HasPrefix(layout, "1 "), strings.HasPrefix(layout, "2 "):
		return false
	}
	return true
}
