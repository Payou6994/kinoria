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

// episodesTTL: how long the cached episode list is served without asking the provider again.
const episodesTTL = 12 * time.Hour

// seriesTitle checks that the title is a series and that a source is configured.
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

// cachedEpisodeTech: technical details of the first described episode of a publication, from the cached episodes.
func (s *Server) cachedEpisodeTech(ctx context.Context, t *store.Title, key int64) (source.Tech, bool) {
	var raw string
	if key == t.SourceID {
		raw, _, _ = s.st.Episodes(ctx, t.ID)
	} else {
		raw, _, _ = s.st.StreamEpisodes(ctx, key)
	}
	var eps []source.Episode
	if raw == "" || json.Unmarshal([]byte(raw), &eps) != nil {
		return source.Tech{}, false
	}
	// The most recently checked episode describes the publication (its sheet comes from the file); otherwise the
	// first one that has a sheet.
	var best *source.Tech
	for _, e := range eps {
		if e.Tech != nil && (best == nil || (e.Tech.Checked > best.Checked)) {
			best = e.Tech
		}
	}
	if best == nil {
		return source.Tech{}, false
	}
	return *best, true
}

// versionEpisodes returns the episodes of another publication of the series (chosen version): from the cache if it
// is recent, otherwise requested from the provider. Their ids are only used for playback: the displayed list,
// progress and "watched" remain those of the main publication (see episodeOf).
func (s *Server) versionEpisodes(ctx context.Context, key int64, src source.Source) ([]source.Episode, error) {
	var cached []source.Episode
	raw, at, err := s.st.StreamEpisodes(ctx, key)
	if err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &cached)
	}
	if !at.IsZero() && time.Since(at) < episodesTTL && len(cached) > 0 {
		return cached, nil
	}
	eps, err := src.Episodes(ctx, key)
	if err != nil {
		if len(cached) > 0 {
			return cached, nil
		}
		return nil, err
	}
	s.applyEpisodeChecks(ctx, eps)
	if b, err := json.Marshal(eps); err == nil && len(eps) > 0 {
		_ = s.st.SetStreamEpisodes(ctx, key, string(b), time.Now())
	}
	return eps, nil
}

// seriesVersion returns the publication to play: the requested one (?source=), otherwise the most faithful one the
// device plays (?best=1, ?caps=). 0: the main publication.
func (s *Server) seriesVersion(r *http.Request, t *store.Title, src source.Source) int64 {
	all, err := s.loadSources(r.Context(), t, src)
	srcs := s.viewer(r).filterSources(all)
	if err != nil || len(srcs) == 0 || len(all) < 2 {
		return 0
	}
	if want, _ := strconv.ParseInt(r.URL.Query().Get("source"), 10, 64); want != 0 {
		for _, v := range srcs {
			if v.ID == want {
				return want
			}
		}
	}
	for _, v := range sourceViews(srcs, s.versionRules(), capsOf(r), 0) {
		if v.Default {
			return v.ID
		}
	}
	return 0
}

// loadEpisodes returns the episodes of a series: from the cache if it is recent, otherwise requested again from the
// provider (call triggered by opening the series). On failure, the old cache is served if it exists.
func (s *Server) loadEpisodes(ctx context.Context, t *store.Title, src source.Source) ([]source.Episode, error) {
	var cached []source.Episode
	raw, at, err := s.st.Episodes(ctx, t.ID)
	if err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &cached)
	}
	if !at.IsZero() && time.Since(at) < episodesTTL && len(cached) > 0 {
		// Cached episodes without titles (kept before TMDb completed them): completed once.
		if bareEpisodes(cached) && s.tmdbEpisodes(ctx, t, cached) {
			s.saveEpisodes(ctx, t, cached, at)
		}
		return cached, nil
	}
	return s.fetchEpisodes(ctx, t, src, cached)
}

// fetchEpisodes asks the provider for a series' episodes and caches them; episodes missing from the previous listing
// (cached) are recorded as new (#289). On failure, the old cache is served if it exists.
func (s *Server) fetchEpisodes(ctx context.Context, t *store.Title, src source.Source, cached []source.Episode) ([]source.Episode, error) {
	eps, err := src.Episodes(ctx, t.SourceID)
	if err != nil {
		if len(cached) > 0 {
			return cached, nil
		}
		return nil, err
	}
	if len(eps) > 0 {
		s.applyEpisodeChecks(ctx, eps)
		s.tmdbEpisodes(ctx, t, eps)
		if err := s.st.RemapEpisodes(ctx, t.ID, renumberedEpisodes(cached, eps)); err != nil {
			// The old list is kept: it is what finds the positions at the next try.
			slog.Warn("episodes: positions not moved to the new numbers", "title", t.Name, "err", err)
			return eps, nil
		}
		s.saveEpisodes(ctx, t, eps, time.Now())
		s.noteNewEpisodes(ctx, t, cached, eps)
	}
	return eps, nil
}

func (s *Server) saveEpisodes(ctx context.Context, t *store.Title, eps []source.Episode, at time.Time) {
	if b, err := json.Marshal(eps); err == nil {
		_ = s.st.SetEpisodes(ctx, t.ID, string(b), at)
	}
}

// episodeCode recognizes an episode title that is only a number ("S01E01", "Épisode 3", "3").
var episodeCode = regexp.MustCompile(`(?i)^\s*(s\d+\s*e\d+|(é|e)pisode\s*\d+|ep?\.?\s*\d+|\d+)\s*$`)

// bareEpisodes: no episode has a real title or overview.
func bareEpisodes(eps []source.Episode) bool {
	for _, e := range eps {
		if e.Plot != "" || (e.Name != "" && !episodeCode.MatchString(e.Name)) {
			return false
		}
	}
	return true
}

// tmdbTried: series for which TMDb was already queried during this run (no new call on every page).
var tmdbTried sync.Map

// tmdbEpisodes completes episodes with TMDb (title, overview, image, date, rating) when the provider only gives a
// number. One TMDb season per provider season; returns true if something was completed.
func (s *Server) tmdbEpisodes(ctx context.Context, t *store.Title, eps []source.Episode) bool {
	tm := s.app.TMDB()
	if tm == nil || t.TMDBID == "" {
		return false
	}
	if _, done := tmdbTried.LoadOrStore(t.ID, true); done && bareEpisodes(eps) {
		return false
	}
	// Seasons asked of TMDb together, four at a time (one after the other, a long series made the first
	// opening of its page wait for every season in turn). At most 40 seasons.
	seasons := map[int]map[int]tmdb.SeasonEpisode{}
	var wanted []int
	for _, e := range eps {
		if _, seen := seasons[e.Season]; e.Season > 0 && e.Number > 0 && !seen && len(wanted) < 40 {
			seasons[e.Season] = nil
			wanted = append(wanted, e.Season)
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for _, n := range wanted {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			list, err := tm.Season(ctx, t.TMDBID, n)
			if err != nil && !errors.Is(err, tmdb.ErrNotFound) {
				slog.Warn("tmdb: episodes", "title", t.Name, "season", n, "err", err)
			}
			byNum := make(map[int]tmdb.SeasonEpisode, len(list))
			for _, te := range list {
				byNum[te.Number] = te
			}
			mu.Lock()
			seasons[n] = byNum
			mu.Unlock()
		}()
	}
	wg.Wait()
	changed := false
	for i := range eps {
		e := &eps[i]
		te, ok := seasons[e.Season][e.Number]
		if e.Season <= 0 || e.Number <= 0 || !ok {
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

// episodes: GET /api/titles/{id}/episodes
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

// episodeView replaces the image served by the provider (address not to be exposed, often over http) with Kinoria's relay.
func episodeView(t *store.Title, e source.Episode) source.Episode {
	// TMDb image: loaded directly by the browser (like posters); the provider's goes through the relay.
	if e.Image != "" && !strings.HasPrefix(e.Image, "https://image.tmdb.org/") {
		e.Image = fmt.Sprintf("/api/titles/%d/episodes/%d/image", t.ID, e.ID)
	}
	return e
}

// episodeImage: GET /api/titles/{id}/episodes/{eid}/image — thumbnail relayed from the source.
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

// episodeOf finds the requested episode ({eid}: id at the source) and the next episode (nil for the last one).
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
			ep := eps[i]
			return t, src, &ep, next, true
		}
	}
	http.Error(w, "épisode introuvable", http.StatusNotFound)
	return nil, nil, nil, nil, false
}

// useVersion plays the episode in the chosen version: same season and same number in the other publication.
// The episode keeps its id (progress, "watched"); only the stream, the format and the details change. Without
// a match, the main publication is played, unless the account may not see it (error). Returns the publication whose
// episode list holds the stream played (0: the main one).
func (s *Server) useVersion(r *http.Request, t *store.Title, src source.Source, ep *source.Episode) (int64, error) {
	key := s.matchVersion(r, t, src, ep)
	if key == 0 && s.mainDenied(r, t, src) {
		return 0, source.Unavailable{Msg: "cet épisode n'existe pas dans les versions autorisées pour ce compte"}
	}
	return key, nil
}

// mainDenied tells whether the series' main publication is in a category denied to the account.
func (s *Server) mainDenied(r *http.Request, t *store.Title, src source.Source) bool {
	v := s.viewer(r)
	if len(v.denied) == 0 {
		return false
	}
	all, err := s.loadSources(r.Context(), t, src)
	if err != nil {
		return true
	}
	for _, p := range all {
		if p.ID == t.SourceID {
			return v.denied[p.Category]
		}
	}
	return false
}

// matchVersion switches the episode to the chosen version, see useVersion (0: it stays on the main publication).
func (s *Server) matchVersion(r *http.Request, t *store.Title, src source.Source, ep *source.Episode) int64 {
	key := s.seriesVersion(r, t, src)
	if key == 0 || key == t.SourceID || ep.Season <= 0 || ep.Number <= 0 {
		return 0
	}
	eps, err := s.versionEpisodes(r.Context(), key, src)
	if err != nil {
		slog.Warn("series: version unavailable", "title", t.Name, "err", err)
		return 0
	}
	for _, v := range eps {
		if v.Season == ep.Season && v.Number == ep.Number {
			ep.UUID, ep.Container, ep.Tech = v.UUID, v.Container, v.Tech
			if v.Duration > 0 {
				ep.Duration = v.Duration
			}
			return key
		}
	}
	return 0
}

func episodeMode(ep *source.Episode) play.Mode {
	if play.DirectContainer(ep.Container) {
		return play.Direct
	}
	return play.Remux
}

// episodePlan picks the playback mode of an episode in the browser, like plan for a movie: Dolby
// audio the browser cannot play (?ac3=0) is converted, HEVC video it cannot decode (?hevc=0) is transcoded when the
// server has hardware for it. The details come from the episode list (ep.Tech); unknown details keep the container's mode.
func (s *Server) episodePlan(r *http.Request, ep *source.Episode) (play.Mode, error) {
	mode := episodeMode(ep)
	if r.URL.Query().Get("direct") == "1" {
		return play.Direct, nil
	}
	var tc source.Tech
	if ep.Tech != nil {
		tc = ep.Tech.Clean()
	}
	if mode == play.Direct && r.URL.Query().Get("ac3") == "0" && tc.AudioCodec != "" && !browserAudio[tc.AudioCodec] {
		mode = play.Remux
	}
	transcode, err := s.videoPlan(r, tc.VideoCodec)
	if err != nil {
		return mode, err
	}
	if transcode {
		mode = play.Transcode
	}
	return mode, nil
}

// episodeLaunchCheck probes an episode a native player (?direct=1) is about to stream when nobody checked it yet,
// from episodeStream's prepare step (before the playback's lease); the result is saved for the next listing.
func (s *Server) episodeLaunchCheck(r *http.Request, t *store.Title, src source.Source, ep *source.Episode) {
	if r.URL.Query().Get("direct") != "1" {
		return
	}
	s.launchCheck(r.Context(), currentUser(r), playbackKey(r, "series", t.ID), t, src, episodeTarget(ep), ep.Tech != nil && ep.Tech.Checked != 0)
}

// episodePlay: GET /api/titles/{id}/episodes/{eid}/play
func (s *Server) episodePlay(w http.ResponseWriter, r *http.Request) {
	t, src, ep, next, ok := s.episodeOf(w, r)
	if !ok {
		return
	}
	if _, err := s.useVersion(r, t, src, ep); err != nil {
		playError(w, err)
		return
	}
	var nextView *source.Episode
	if next != nil {
		n := episodeView(t, *next)
		nextView = &n
	}
	mode, err := s.episodePlan(r, ep)
	if err != nil {
		playError(w, err)
		return
	}
	out := map[string]any{
		"mode": mode, "container": ep.Container, "duration": max(ep.Duration, s.play.Duration(episodeTarget(ep))),
		"title": t, "episode": episodeView(t, *ep), "next": nextView, "tracks": s.tracksOf(episodeTarget(ep)),
	}
	// Quality of the episode played, from the details attached to the episode list.
	if ep.Tech != nil {
		out["resolution"], out["hdr"] = resolution(ep.Tech.Width, ep.Tech.Height), ep.Tech.HDR
		out["frameRate"] = fps(ep.Tech.FrameRate) // display rate matching in the native players
	}
	// Opening and end credits of this file, when known (intro.go): « Passer le générique » and the next episode card.
	if m, err := s.st.EpisodeMarkers(r.Context(), ep.UUID); err == nil {
		if m.IntroStart >= 0 && m.IntroEnd > m.IntroStart {
			out["intro"] = map[string]float64{"start": m.IntroStart, "end": m.IntroEnd}
		}
		if m.CreditsStart > 0 {
			out["credits"] = m.CreditsStart
		}
	}
	writeJSON(w, out)
}

// episodeTracks: GET /api/titles/{id}/episodes/{eid}/tracks
func (s *Server) episodeTracks(w http.ResponseWriter, r *http.Request) {
	t, src, ep, _, ok := s.episodeOf(w, r)
	if !ok {
		return
	}
	if _, err := s.useVersion(r, t, src, ep); err != nil {
		playError(w, err)
		return
	}
	if d := s.play.Duration(episodeTarget(ep)); d > 0 {
		w.Header().Set("X-Duration", strconv.Itoa(d))
	}
	writeJSON(w, s.tracksOf(episodeTarget(ep)))
}

// episodeStream: GET /api/titles/{id}/episodes/{eid}/stream
func (s *Server) episodeStream(w http.ResponseWriter, r *http.Request) {
	w = &sentWriter{ResponseWriter: w, admin: isAdmin(r)}
	t, src, ep0, _, ok := s.episodeOf(w, r)
	if !ok {
		return
	}
	// A single playback per series and per device: moving to the next episode does not count twice.
	label := fmt.Sprintf("la série « %s » (%s)", t.Name, episodeLabel(ep0))
	r, done, ok := s.track(w, r, fmt.Sprintf("%d:series:%d", userID(r), t.ID), label,
		store.HistoryEntry{Kind: "series", TitleID: t.ID, Name: t.Name, Detail: episodeLabel(ep0)})
	if !ok {
		return
	}
	defer done()
	s.failover(w, r, t, src, playbackKey(r, "series", t.ID), label, func(r *http.Request) (source.Ref, func() error, error) {
		ep := *ep0
		key, err := s.useVersion(r, t, src, &ep)
		if err != nil {
			return source.Ref{}, nil, err
		}
		s.episodeLists.Store(ep.UUID, episodeList{titleID: t.ID, key: key})
		s.episodeLaunchCheck(r, t, src, &ep) // before the playback takes its lease
		return episodeTarget(&ep), func() error { return s.serveEpisode(w, r, t, src, &ep) }, nil
	})
}

// serveEpisode plays an episode: original file (native player, MP4), otherwise conversion.
func (s *Server) serveEpisode(w http.ResponseWriter, r *http.Request, t *store.Title, src source.Source, ep *source.Episode) error {
	// direct=1: native player (Kinoria TV), original file without conversion.
	mode, err := s.episodePlan(r, ep)
	if err != nil {
		return err
	}
	if mode == play.Direct {
		return play.ServeDirect(w, r, src, episodeTarget(ep))
	}
	start, _ := strconv.ParseFloat(r.URL.Query().Get("start"), 64)
	target := episodeTarget(ep)
	audio := s.audioParam(r, target)
	var tc source.Tech
	if ep.Tech != nil {
		tc = ep.Tech.Clean()
	}
	out := s.appleAudio(r, target, audio, tc)
	w.Header().Set("Kinoria-Audio", out.String())
	if mode == play.Transcode {
		return s.play.ServeTranscode(w, r, src, target, s.hardware().Device, max(start, 0),
			play.TranscodeOpts{Width: tc.Width, Height: tc.Height, HDR: tc.HDR != "", Audio: audio, AudioOut: out, FPS: fps(tc.FrameRate),
				SoftwareDecode: play.LegacyVideo(tc.VideoCodec) != ""}, subsParam(r, t.ID, ep.ID))
	}
	setBitrate(w, tc.Bitrate)
	return s.play.ServeRemux(w, r, src, target, max(start, 0), audio, out, subsParam(r, t.ID, ep.ID))
}

func episodeTarget(ep *source.Episode) source.Ref {
	return source.Ref{Kind: "episode", ID: ep.UUID, Container: ep.Container}
}

// episodeLabel: "S2E7" (or the episode name if it has no number).
func episodeLabel(ep *source.Episode) string {
	if ep.Season > 0 && ep.Number > 0 {
		return fmt.Sprintf("S%dE%d", ep.Season, ep.Number)
	}
	if ep.Name != "" {
		return ep.Name
	}
	return "un épisode"
}
