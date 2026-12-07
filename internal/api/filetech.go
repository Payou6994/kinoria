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

// fileSeen corrects the technical details of a movie version from what ffmpeg described of the file when a
// conversion started (see play.Player.OnFile): actual resolution, HDR and Dolby Vision, all audio tracks. Provider
// details are often missing (some 4K ones have none) or guessed from the category name; version ranking, badges
// and the Quality filter then rely on the file itself.
func (s *Server) fileSeen(t source.Ref, f play.FileInfo) {
	if t.Kind == "episode" {
		s.episodeFileSeen(t, f)
		return
	}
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
		slog.Warn("technical details not corrected", "err", err)
		return
	}
	// Main publication of the title: its details are also the title's (loadTech).
	if title, err := s.st.Get(ctx, titleID); err == nil && title != nil && title.SourceID == key {
		_ = s.st.SetTech(ctx, titleID, string(b))
	}
	_ = s.st.RefreshQuality(ctx, titleID, catalog.StreamQuality)
	if old.HDR != tc.HDR || old.Width != tc.Width {
		slog.Info("technical details corrected from the file", "title", titleID, "resolution", resolution(tc.Width, tc.Height), "hdr", tc.HDR)
	}
}

// mergeFileTech keeps the declared details (bitrate, frame rate) and corrects them with the file: video, HDR,
// duration and audio tracks, which are authoritative.
func mergeFileTech(tc source.Tech, f play.FileInfo, container string) source.Tech {
	if tc.Container == "" {
		tc.Container = container
	}
	hdr10plus := tc.HDR == "HDR10+"
	tc.VideoCodec, tc.HDR, tc.DVProfile = f.VideoCodec, f.HDR, f.DVProfile
	if hdr10plus && f.HDR == "HDR10" {
		// ffmpeg's description shows HDR10+ as HDR10 (its dynamic metadata is per frame): the declared HDR10+ is kept
		// for the version ranking and the badges (ticket #157).
		tc.HDR = "HDR10+"
	}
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

// episodeList: the cached episode list holding a stream: the series' main publication (key 0) or another one.
type episodeList struct {
	titleID int64
	key     int64
}

// episodeFileSeen corrects an episode's technical details in its cached list, like fileSeen for a movie (ticket
// #157): provider details of episodes are often missing; version ranking (cachedEpisodeTech), the conversion plan
// and the native players' frame rate then rely on the file. The correction lasts until the list is fetched again.
func (s *Server) episodeFileSeen(t source.Ref, f play.FileInfo) {
	v, ok := s.episodeLists.Load(t.ID) // kept: the episode's audio needs it too (intro.go)
	if !ok {
		return
	}
	at := v.(episodeList)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var raw string
	var when time.Time
	if at.key == 0 {
		raw, when, _ = s.st.Episodes(ctx, at.titleID)
	} else {
		raw, when, _ = s.st.StreamEpisodes(ctx, at.key)
	}
	var eps []source.Episode
	if raw == "" || json.Unmarshal([]byte(raw), &eps) != nil {
		return
	}
	for i := range eps {
		if eps[i].UUID != t.ID {
			continue
		}
		var old source.Tech
		if eps[i].Tech != nil {
			old = *eps[i].Tech
		}
		tc := mergeFileTech(old, f, t.Container)
		if reflect.DeepEqual(tc, old) {
			return
		}
		eps[i].Tech = &tc
		b, err := json.Marshal(eps)
		if err != nil {
			return
		}
		if at.key == 0 {
			err = s.st.SetEpisodes(ctx, at.titleID, string(b), when)
		} else {
			err = s.st.SetStreamEpisodes(ctx, at.key, string(b), when)
		}
		if err != nil {
			slog.Warn("episode technical details not corrected", "err", err)
			return
		}
		if old.HDR != tc.HDR || old.Width != tc.Width {
			slog.Info("episode technical details corrected from the file", "title", at.titleID, "resolution", resolution(tc.Width, tc.Height), "hdr", tc.HDR)
		}
		return
	}
}
