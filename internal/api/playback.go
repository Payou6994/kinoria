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
	"kinoria/internal/xtream"
)

// playable checks that the title exists, is a movie and that a source is configured.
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

// sentWriter remembers whether the response has started: an error occurring afterwards is no longer written to the
// body, where it would mix with the movie bytes (native players see a file changing under their eyes).
type sentWriter struct {
	http.ResponseWriter
	sent  bool
	admin bool // administrator account: sees the technical reason of a conversion failure
}

func (w *sentWriter) WriteHeader(code int) {
	w.sent = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *sentWriter) Write(p []byte) (int, error) {
	w.sent = true
	return w.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the connection (flushing, deadlines).
func (w *sentWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func playError(w http.ResponseWriter, err error) {
	// Conversion stopped by ffmpeg: its reason, for an administrator (see sentWriter.admin).
	var fe *play.FFmpegError
	if sw, ok := w.(*sentWriter); ok && !sw.sent && sw.admin && errors.As(err, &fe) && fe.Reason != "" {
		slog.Error("api", "err", err)
		http.Error(w, "La conversion a échoué : "+fe.Reason, http.StatusInternalServerError)
		return
	}
	if sw, ok := w.(*sentWriter); ok && sw.sent {
		if !errors.Is(err, context.Canceled) {
			slog.Warn("playback interrupted after the response started", "err", err)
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
	case errors.Is(err, xtream.ErrAuth):
		// 401 / 403 on a stream: shown as « erreur interne » before the audit of 3 December 2026.
		http.Error(w, refusedByProvider, http.StatusBadGateway)
	default:
		fail(w, err)
	}
}

// refusedByProvider: the provider refuses the stream itself (HTTP 401 / 403).
const refusedByProvider = "Le fournisseur refuse cette lecture : abonnement expiré ou suspendu, ou connexion déjà utilisée ailleurs."

// errNoTranscode: the browser cannot play the video (HEVC, or an old codec) and the server cannot transcode it.
type errNoTranscode struct{ reason, advice, codec string }

// hevcAdvice: what to do when this browser cannot play HEVC, depending on the device (browser identifier).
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
	if name := legacyVideo[e.codec]; name != "" {
		msg = "Les navigateurs ne lisent pas la vidéo " + name + " de ce film et le transcodage matériel n'est pas disponible sur le serveur."
	}
	if e.reason != "" {
		msg += " (" + e.reason + ")"
	}
	return msg + " " + e.advice
}

// legacyVideo: video codecs no browser plays (ffmpeg name → displayed name), converted to H.264 by the GPU (ticket
// #157); copied as is, they gave a black picture.
var legacyVideo = map[string]string{
	"mpeg1video": "MPEG-1", "mpeg2video": "MPEG-2", "vc1": "VC-1", "wmv3": "WMV", "mpeg4": "MPEG-4 Part 2",
	"msmpeg4v3": "MPEG-4 Part 2", "msmpeg4v2": "MPEG-4 Part 2",
}

// videoPlan decides whether the browser's video must be transcoded: HEVC it cannot decode (?hevc=0), or an old codec
// no browser plays. Without GPU hardware, the error explains what to do instead.
func (s *Server) videoPlan(r *http.Request, codec string) (transcode bool, err error) {
	legacy := legacyVideo[codec] != ""
	if !legacy && (codec != "hevc" || r.URL.Query().Get("hevc") != "0") {
		return false, nil
	}
	if hw := s.hardware(); !hw.Available {
		advice := hevcAdvice(r.UserAgent())
		if legacy {
			advice = "Lisez-le avec l'application Kinoria TV ou iPhone, ou choisissez une autre version."
		}
		return false, errNoTranscode{hw.Message, advice, codec}
	}
	return true, nil
}

// browserAudio: audio formats every browser plays in an MP4.
var browserAudio = map[string]bool{"aac": true, "mp3": true, "opus": true, "flac": true}

// plan picks the playback mode: direct or remux depending on the container, transcoding if the browser signaled
// (?hevc=0) that it cannot play HEVC and the movie's video is HEVC.
// The source (version) comes from ?source= or from the default choice (sources.go).
func (s *Server) plan(r *http.Request, t *store.Title, src source.Source) (play.Info, source.Tech, source.Ref, error) {
	ver, known := s.pickSource(r, t, src)
	target := movieTarget(src, t, ver, known)
	var info play.Info
	var tc source.Tech
	if r.URL.Query().Get("direct") == "1" {
		// Native player (Kinoria TV): it plays the original file itself, without conversion.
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
		// General details of the movie (version chosen by the source): duration and codec, for lack of anything better.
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
		// The browser cannot play Dolby audio (Chrome, Firefox): an MP4 with AC3, E-AC3, DTS or TrueHD audio played as
		// is would show the picture without sound. It is converted (video copied, audio to AAC).
		if tc.AudioCodec == "" {
			tc, _ = s.loadTech(r.Context(), t, src, true)
		}
		if !browserAudio[tc.AudioCodec] && tc.AudioCodec != "" {
			info.Mode = play.Remux
		}
	}
	if r.URL.Query().Get("hevc") == "0" && tc.VideoCodec == "" {
		// Details not cached yet: request them (playback started by the user).
		tc, _ = s.loadTech(r.Context(), t, src, true)
	}
	transcode, err := s.videoPlan(r, tc.VideoCodec)
	if err != nil {
		return info, tc, target, err
	}
	if transcode {
		info.Mode = play.Transcode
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
		// Duration missing from the catalog: the one from the technical details, otherwise the one reported by ffmpeg.
		duration = tc.Duration
	}
	if duration == 0 {
		duration = s.play.Duration(target)
	}
	// Displayed quality: the one deduced for the version played (the provider's details are sometimes wrong).
	res, hdr := resolution(tc.Width, tc.Height), tc.HDR
	if ver, ok := s.pickSource(r, t, src); ok {
		v := describe(ver, s.versionRules())
		res, hdr = v.Resolution, v.HDR
	}
	// tonemapOff: HDR the GPU failed to convert during a previous conversion (washed-out colors).
	writeJSON(w, map[string]any{"mode": info.Mode, "container": info.Container, "duration": duration, "title": t, "tonemapOff": info.Mode == play.Transcode && hdr != "" && s.play.TonemapFailed(target),
		"tracks": s.tracksOf(target), "resolution": res, "hdr": hdr, "frameRate": fps(tc.FrameRate)})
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
	s.failover(w, r, t, src, fmt.Sprintf("movie:%d", t.ID), label, func(r *http.Request) (source.Ref, func() error, error) {
		info, tc, target, err := s.plan(r, t, src)
		return target, func() error { return s.serveMovie(w, r, t, src, info, tc, target) }, err
	})
}

// serveMovie plays a movie in the chosen mode (direct, conversion, transcoding).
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
			play.TranscodeOpts{Width: tc.Width, Height: tc.Height, HDR: tc.HDR != "", Audio: audio, AudioOut: out, FPS: fps(tc.FrameRate),
				SoftwareDecode: legacyVideo[tc.VideoCodec] != ""}, subsParam(r, t.ID, 0))
	default:
		audio := s.audioParam(r, target)
		out := s.appleAudio(r, target, audio, tc)
		w.Header().Set("Kinoria-Audio", out.String()) // audio processing, picked up by the HLS session (label)
		setBitrate(w, tc.Bitrate)
		return s.play.ServeRemux(w, r, src, target, start, audio, out, subsParam(r, t.ID, 0))
	}
}

// fps reads a frame rate from the technical details ("23,976", "25"); 0 if it is unreadable.
func fps(s string) float64 {
	v, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
	if err != nil || v <= 0 || v > 300 {
		return 0
	}
	return v
}

// setBitrate announces the file bitrate (kb/s, technical details) to the HLS session, which derives the BANDWIDTH
// of its master playlist from it; nothing if the bitrate is unknown.
func setBitrate(w http.ResponseWriter, kbps int) {
	if kbps > 0 {
		w.Header().Set("Kinoria-Bitrate", strconv.Itoa(kbps))
	}
}

// loadTech reads the cached technical details; with fetch, requests them from the source if needed and saves them.
// Without fetch, no call is made (the details trigger a provider call).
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

// resolution gives the usual name of a resolution (4K, 1080p, 720p, SD).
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

// tech returns a movie's technical details: cached, otherwise requested once from the source then saved.
func (s *Server) tech(w http.ResponseWriter, r *http.Request) {
	t, src, ok := s.playable(w, r)
	if !ok {
		return
	}
	// Details of the version played: the specified one (?source=), otherwise the one the device plays by default (?best=1, ?caps=).
	if ver, ok := s.pickSource(r, t, src); ok && ver.ID != t.SourceID {
		tc := ver.Tech.Clean()
		if !ver.HasTech || tc.Container == "" {
			// No details for this version: only its format, rather than another version's details.
			tc = source.Tech{Container: ver.Container}
		}
		writeJSON(w, s.techView(tc))
		return
	}
	if tc, ok := s.loadTech(r.Context(), t, src, true); ok {
		writeJSON(w, s.techView(tc))
		return
	}
	// Details unavailable: make do with the format known from the source, without saving it.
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

// tracksOf returns the known tracks of a file (never nil, for stable JSON).
func (s *Server) tracksOf(target source.Ref) []play.Track {
	if t := s.play.Tracks(target); t != nil {
		return t
	}
	return []play.Track{}
}

// audioParam reads ?audio=N (audio track index). An unknown index or one outside the known tracks falls back to the first.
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

// movieTracks: GET /api/titles/{id}/tracks — the movie's tracks, known once a conversion has started.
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

// appleAudio picks the audio of a conversion. Safari and the iOS app (HLS session, hlsaudio=1): AC3 and E-AC3
// copied (5.1 and Atmos kept), other multichannel audio (DTS, TrueHD…) to E-AC3 5.1. Other browsers only play
// AAC: AAC 5.1 for multichannel audio (all of them play it), otherwise stereo AAC. The track is described by the
// file's known tracks, failing that by its technical details (first track).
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
	// AAC already: every browser plays it, copied as is rather than encoded a second time (ticket #157).
	if codec == "aac" {
		return play.AudioCopyAAC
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

// multichannel tells whether a channel layout described by ffmpeg ("5.1(side)", "stereo", "6 channels") has more
// than two channels.
func multichannel(layout string) bool {
	switch {
	case layout == "", layout == "mono", layout == "stereo", strings.HasPrefix(layout, "1 "), strings.HasPrefix(layout, "2 "):
		return false
	}
	return true
}
