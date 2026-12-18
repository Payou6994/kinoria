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

// fileSeen is the hook for a conversion that started (see play.Player.OnFile): size is the file size the relay learnt
// from the provider (0: unknown), which measures the bitrate.
func (s *Server) fileSeen(t source.Ref, f play.FileInfo, size int64) {
	if t.Kind == "pattern" {
		return // bundled test pattern: not a catalogue file
	}
	s.fileChecked(t, f, size)
}

// fileChecked corrects the technical details of a movie or episode version from what ffmpeg or ffprobe described of
// the file: actual resolution, HDR and Dolby Vision, all audio tracks. The sheet is marked checked, with the bitrate
// measured from size (bytes, 0 when unknown). Provider details are often missing (some 4K ones have none) or guessed
// from the category name; version ranking, badges and the Quality filter then rely on the file itself.
func (s *Server) fileChecked(t source.Ref, f play.FileInfo, size int64) {
	if t.Kind == "pattern" {
		return
	}
	if t.Kind == "episode" {
		s.episodeChecked(t, f, size)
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
	tc := mergeFileTech(old, f, t.Container, size, time.Now())
	if !sheetChanged(old, tc) {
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

// sheetChanged tells whether tc must be written over old: anything but the check date changed, or old was never
// checked. A sheet that only got a newer date is not rewritten (no write loop).
func sheetChanged(old, tc source.Tech) bool {
	if old.Checked == 0 {
		return true
	}
	tc.Checked = old.Checked
	return !reflect.DeepEqual(tc, old)
}

// mergeFileTech keeps the declared details (bitrate, frame rate) and corrects them with the file: video, HDR,
// duration and audio tracks, which are authoritative. It marks the sheet checked at now and measures the bitrate
// from size (bytes) and the duration; without a size nothing is measured.
func mergeFileTech(tc source.Tech, f play.FileInfo, container string, size int64, now time.Time) source.Tech {
	if tc.Container == "" {
		tc.Container = container
	}
	declared := tc.HDR
	tc.VideoCodec, tc.HDR, tc.DVProfile = f.VideoCodec, f.HDR, f.DVProfile
	if declared == "HDR10+" && f.HDR == "HDR10" {
		// ffmpeg's description shows HDR10+ as HDR10 (its dynamic metadata is per frame): the declared HDR10+ is kept
		// for the version ranking and the badges.
		tc.HDR = "HDR10+"
	}
	switch {
	case tc.HDR != "":
		tc.ClaimedHDR = ""
	case declared != "":
		tc.ClaimedHDR = declared // announced by the provider, absent from the file
	}
	if f.Width > 0 && f.Height > 0 {
		tc.Width, tc.Height = f.Width, f.Height
	}
	if f.Duration > 0 {
		tc.Duration = f.Duration
	}
	tc.Checked = now.Unix()
	if size > 0 && tc.Duration > 0 { // without a size, the bitrate measured earlier is kept
		tc.MeasuredBitrate = int(size * 8 / int64(tc.Duration) / 1000)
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

// episodeChecked corrects an episode's technical details like fileChecked for a movie (ticket #157): provider details
// of episodes are often missing; version ranking (cachedEpisodeTech), the conversion plan and the native players' frame
// rate then rely on the file. The sheet is kept in the episode checks, so it outlives the cached list (#287), and
// written in that list when the episode was played from one. It then also describes the series' publication, for the
// Quality filter.
func (s *Server) episodeChecked(t source.Ref, f play.FileInfo, size int64) {
	var at episodeList
	v, ok := s.episodeLists.Load(t.ID) // kept: the episode's audio needs it too (intro.go)
	if ok {
		at = v.(episodeList)
	}
	s.episodeCheckedIn(t, f, size, at, ok)
}

// episodeCheckedIn is episodeChecked for an episode of the cached list at (inList false: no list known, only the
// episode checks are written). The background probe names the list itself: its episodes were never played.
func (s *Server) episodeCheckedIn(t source.Ref, f play.FileInfo, size int64, at episodeList, inList bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var eps []source.Episode
	var when time.Time
	idx := -1
	if inList {
		var raw string
		if at.key == 0 {
			raw, when, _ = s.st.Episodes(ctx, at.titleID)
		} else {
			raw, when, _ = s.st.StreamEpisodes(ctx, at.key)
		}
		if raw != "" && json.Unmarshal([]byte(raw), &eps) == nil {
			for i := range eps {
				if eps[i].UUID == t.ID {
					idx = i
				}
			}
		}
	}
	var old source.Tech
	if idx >= 0 && eps[idx].Tech != nil {
		old = *eps[idx].Tech
	} else if kept, _ := s.st.EpisodeChecks(ctx, []string{t.ID}); kept[t.ID] != "" {
		_ = json.Unmarshal([]byte(kept[t.ID]), &old)
	}
	tc := mergeFileTech(old, f, t.Container, size, time.Now())
	if !sheetChanged(old, tc) && (idx < 0 || (eps[idx].Tech != nil && eps[idx].Tech.Checked != 0)) {
		return // nothing new, in the checks nor in the list
	}
	b, err := json.Marshal(tc)
	if err != nil {
		return
	}
	if err := s.st.SetEpisodeCheck(ctx, t.ID, string(b), time.Now()); err != nil {
		slog.Warn("episode check not kept", "err", err)
	}
	if idx < 0 {
		return
	}
	eps[idx].Tech = &tc
	lb, err := json.Marshal(eps)
	if err != nil {
		return
	}
	if at.key == 0 {
		err = s.st.SetEpisodes(ctx, at.titleID, string(lb), when)
	} else {
		err = s.st.SetStreamEpisodes(ctx, at.key, string(lb), when)
	}
	if err != nil {
		slog.Warn("episode technical details not corrected", "err", err)
		return
	}
	// The checked file also describes the publication: the Quality filter follows it.
	key := at.key
	if key == 0 {
		if title, err := s.st.Get(ctx, at.titleID); err == nil && title != nil {
			key = title.SourceID
		}
	}
	if key != 0 {
		if err := s.st.SetStreamTech(ctx, "series", key, string(b)); err != nil {
			slog.Warn("series technical details not corrected", "err", err)
		} else if err := s.st.RefreshQuality(ctx, at.titleID, catalog.StreamQuality); err != nil {
			slog.Warn("series qualities not refreshed", "err", err)
		}
	}
	if old.HDR != tc.HDR || old.Width != tc.Width {
		slog.Info("episode technical details corrected from the file", "title", at.titleID, "resolution", resolution(tc.Width, tc.Height), "hdr", tc.HDR)
	}
}

// applyEpisodeChecks puts the sheets read from the files over those of a list just received from the provider, which
// has none or only declared ones; true if an episode changed.
func (s *Server) applyEpisodeChecks(ctx context.Context, eps []source.Episode) bool {
	uuids := make([]string, 0, len(eps))
	for _, e := range eps {
		if e.UUID != "" {
			uuids = append(uuids, e.UUID)
		}
	}
	kept, err := s.st.EpisodeChecks(ctx, uuids)
	if err != nil {
		slog.Warn("episode checks not read", "err", err)
		return false
	}
	if len(kept) == 0 {
		return false
	}
	changed := false
	for i := range eps {
		raw := kept[eps[i].UUID]
		var tc source.Tech
		if raw == "" || json.Unmarshal([]byte(raw), &tc) != nil {
			continue
		}
		if eps[i].Tech == nil || !reflect.DeepEqual(*eps[i].Tech, tc) {
			eps[i].Tech = &tc
			changed = true
		}
	}
	return changed
}
