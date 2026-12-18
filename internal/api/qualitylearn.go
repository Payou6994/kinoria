package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"time"

	"kinoria/internal/source"
	"kinoria/internal/store"
)

// Versions checked in the background (ticket #287): the header of each version of a film or an episode worth
// choosing between is probed (probeQuality) while the provider connection is free, so that the sheet and the quality
// shown are those of the file, not the provider's declaration. It shares the learning's connection, lease and
// settings (creditsSettings: on/off and hours; no data budget of its own: a header is a few hundred kilobytes), and
// gives way to any playback the same way (learning.yield).
const (
	probeRecent = 50             // latest additions considered, after those being watched and in a list
	probeBatch  = 100            // titles looked at per pass
	probeRetry  = 24 * time.Hour // a version tried is not tried again before this
)

// probeNext checks one version (a film's, or an episode of a series' publication) of the first title that has one
// left. It answers whether a probe was made, failed ones included (the next step follows soon); false when nothing
// is left, the connection is busy, the settings forbid it or a playback stopped the probe.
func (s *Server) probeNext(ctx context.Context) bool {
	src := s.app.Source()
	if src == nil || !s.creditsSettings(ctx).allows(time.Now()) {
		return false
	}
	cands, err := s.st.QualityCandidates(ctx, probeRecent, probeBatch)
	if err != nil {
		return false
	}
	for _, c := range cands {
		if ctx.Err() != nil {
			return false
		}
		t, err := s.st.Get(ctx, c.TitleID)
		if err != nil || t == nil {
			continue
		}
		var targets []source.Ref
		if t.Kind == "movie" {
			targets = s.movieProbes(ctx, t)
		} else {
			targets = s.seriesProbes(ctx, t, src, c.Episode)
		}
		if len(targets) == 0 {
			continue
		}
		return s.probeVersion(ctx, src, t, targets[0])
	}
	return false
}

// probeVersion probes one version on the provider connection, if it is free, and records what the file says. It
// answers whether the probe was made.
func (s *Server) probeVersion(ctx context.Context, src source.Source, t *store.Title, ref source.Ref) bool {
	key := ref.Kind + ":" + ref.ID
	failed := false
	err := s.withBackgroundLease(ctx, src, refSource(ref), "0:probe:"+key, t.Name,
		fmt.Sprintf("la vérification de la qualité de « %s »", t.Name), func(j *learnJob) error {
			f, size, err := s.prober()(j.ctx, j.src, ref)
			if err == nil {
				j.served = true // the provider's connection was used, however briefly
			}
			if j.ctx.Err() != nil {
				return j.ctx.Err() // a playback needs the connection: nothing is saved
			}
			if err != nil {
				slog.Debug("quality check failed", "title", t.ID, "ref", key, "err", err)
				failed = true
				return nil
			}
			s.fileChecked(ref, f, size)
			return nil
		})
	if err != nil {
		return false // the connection is busy, or a playback stopped the probe
	}
	s.learning.mu.Lock()
	if s.learning.probeTried == nil {
		s.learning.probeTried = map[string]time.Time{}
	}
	for k, at := range s.learning.probeTried {
		if time.Since(at) >= probeRetry {
			delete(s.learning.probeTried, k)
		}
	}
	s.learning.probeTried[key] = time.Now()
	s.learning.mu.Unlock()
	if failed {
		slog.Info("quality: version not probed", "title", t.Name, "ref", key)
	}
	return true
}

// techChecked tells whether a stored technical sheet (JSON) was read from the file.
func techChecked(raw string) bool {
	var tc source.Tech
	return raw != "" && json.Unmarshal([]byte(raw), &tc) == nil && tc.Checked != 0
}

// recentlyTried tells whether a version was tried less than probeRetry ago.
func (s *Server) recentlyTried(ref source.Ref) bool {
	s.learning.mu.Lock()
	defer s.learning.mu.Unlock()
	at, ok := s.learning.probeTried[ref.Kind+":"+ref.ID]
	return ok && time.Since(at) < probeRetry
}

// movieProbes returns the versions of a movie that nobody checked and that were not tried lately, in stream order.
func (s *Server) movieProbes(ctx context.Context, t *store.Title) []source.Ref {
	streams, err := s.st.Streams(ctx, t.ID)
	if err != nil {
		return nil
	}
	var out []source.Ref
	for _, st := range streams {
		if st.Kind != "movie" || techChecked(st.Tech) {
			continue
		}
		ref := source.Ref{Kind: "movie", ID: strconv.FormatInt(st.Key, 10), Container: st.Container}
		if !s.recentlyTried(ref) {
			out = append(out, ref)
		}
	}
	return out
}

// seriesProbes returns the episodes to probe for a series, publication by publication (the main one first): the
// episode a profile is at (at: its id in the main publication), then one per season that has no checked episode yet.
func (s *Server) seriesProbes(ctx context.Context, t *store.Title, src source.Source, at int64) []source.Ref {
	streams, err := s.st.Streams(ctx, t.ID)
	if err != nil {
		return nil
	}
	lists := map[int64][]source.Episode{}
	load := func(key int64) []source.Episode {
		if eps, ok := lists[key]; ok {
			return eps
		}
		var eps []source.Episode
		var err error
		if key == t.SourceID {
			eps, err = s.loadEpisodes(ctx, t, src)
		} else {
			eps, err = s.versionEpisodes(ctx, key, src)
		}
		if err != nil {
			eps = nil
		}
		s.applyEpisodeChecks(ctx, eps)
		lists[key] = eps
		return eps
	}
	// The episode being watched, as a season and a number: the other publications number their ids differently.
	curSeason, curNumber := -1, -1
	if at > 0 {
		for _, e := range load(t.SourceID) {
			if e.ID == at {
				curSeason, curNumber = e.Season, e.Number
			}
		}
	}
	var out []source.Ref
	for _, st := range streams {
		if st.Kind != "series" {
			continue
		}
		for _, e := range episodesToProbe(load(st.Key), curSeason, curNumber) {
			if ref := episodeRef(&e); !s.recentlyTried(ref) {
				out = append(out, ref)
			}
		}
	}
	return out
}

// episodesToProbe returns the unchecked episodes of a publication worth probing, in order: the one being watched
// (cur: its season and number, -1: none), then the first of each season with no checked episode (the specials,
// season 0, only when there is nothing else).
func episodesToProbe(eps []source.Episode, curSeason, curNumber int) []source.Episode {
	unchecked := func(e source.Episode) bool { return e.UUID != "" && (e.Tech == nil || e.Tech.Checked == 0) }
	var out []source.Episode
	for _, e := range eps {
		if e.Season == curSeason && e.Number == curNumber && unchecked(e) {
			out = append(out, e)
			break
		}
	}
	bySeason := map[int][]source.Episode{}
	var seasons []int
	for _, e := range eps {
		if _, ok := bySeason[e.Season]; !ok {
			seasons = append(seasons, e.Season)
		}
		bySeason[e.Season] = append(bySeason[e.Season], e)
	}
	sort.Ints(seasons)
	for _, n := range seasons {
		if n == 0 && len(seasons) > 1 {
			continue
		}
		var first *source.Episode
		done := false
		for i, e := range bySeason[n] {
			if e.Tech != nil && e.Tech.Checked != 0 {
				done = true
				break
			}
			if unchecked(e) && (first == nil || e.Number < first.Number) {
				first = &bySeason[n][i]
			}
		}
		if done || first == nil || (len(out) > 0 && out[0].UUID == first.UUID) {
			continue
		}
		out = append(out, *first)
	}
	return out
}
