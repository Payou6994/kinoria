package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"reflect"
	"strconv"
	"time"

	"kinoria/internal/catalog"
	"kinoria/internal/play"
	"kinoria/internal/source"
)

// fileSeen corrige la fiche technique d'une version de film d'après ce que ffmpeg a décrit du fichier au démarrage
// d'une conversion (voir play.Player.OnFile) : définition, HDR et Dolby Vision réels, toutes les pistes son. Les
// fiches du fournisseur sont souvent absentes (certaines 4K n'en ont aucune) ou déduites du nom de la catégorie ; le
// classement des versions, les pastilles et le filtre Qualité s'appuient ensuite sur le fichier lui-même.
func (s *Server) fileSeen(t source.Ref, f play.FileInfo) {
	if t.Kind != "movie" {
		return
	}
	key, err := strconv.ParseInt(t.ID, 10, 64)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	titleID, raw, ok, err := s.st.StreamTech(ctx, "movie", key)
	if err != nil || !ok {
		return
	}
	var old source.Tech
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &old)
	}
	tc := mergeFileTech(old, f, t.Container)
	if reflect.DeepEqual(tc, old) {
		return
	}
	b, err := json.Marshal(tc)
	if err != nil {
		return
	}
	if err := s.st.SetStreamTech(ctx, "movie", key, string(b)); err != nil {
		slog.Warn("fiche technique non corrigée", "err", err)
		return
	}
	// Publication principale du titre : sa fiche est aussi celle du titre (loadTech).
	if title, err := s.st.Get(ctx, titleID); err == nil && title != nil && title.SourceID == key {
		_ = s.st.SetTech(ctx, titleID, string(b))
	}
	_ = s.st.RefreshQuality(ctx, titleID, catalog.StreamQuality)
	if old.HDR != tc.HDR || old.Width != tc.Width {
		slog.Info("fiche technique corrigée d'après le fichier", "titre", titleID, "définition", resolution(tc.Width, tc.Height), "hdr", tc.HDR)
	}
}

// mergeFileTech garde la fiche déclarée (débit, cadence) et la corrige par le fichier : vidéo, HDR, durée et pistes
// son, qui font foi.
func mergeFileTech(tc source.Tech, f play.FileInfo, container string) source.Tech {
	if tc.Container == "" {
		tc.Container = container
	}
	tc.VideoCodec, tc.HDR = f.VideoCodec, f.HDR
	if f.Width > 0 && f.Height > 0 {
		tc.Width, tc.Height = f.Width, f.Height
	}
	if f.Duration > 0 {
		tc.Duration = f.Duration
	}
	var audio []source.AudioTrack
	for _, tr := range f.Tracks {
		if tr.Kind == "audio" {
			audio = append(audio, source.AudioTrack{Codec: tr.Codec, Profile: tr.Profile, Channels: play.Channels(tr.Channels), Lang: tr.Lang, Title: tr.Title})
		}
	}
	if len(audio) > 0 {
		tc.Audio = audio
		tc.AudioCodec, tc.AudioProfile, tc.Channels = audio[0].Codec, audio[0].Profile, audio[0].Channels
	}
	return tc
}
