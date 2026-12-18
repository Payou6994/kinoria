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
// settings (creditsSettings: on/off and hours; no data budget of its own: a header is a few hundred kilobytes, which
// are counted in the learning's day budget through withBackgroundLease, as the budget is only a cap), and
// gives way to any playback the same way (learning.yield).
const (
	probeRecent = 50             // latest additions considered, after those being watched and in a list
	probeBatch  = 100            // titles looked at per pass
	probeRetry  = 24 * time.Hour // a version tried is not tried again before this
)

// probeResult is what a probe step found.
type probeResult int

const (
	probeNone    probeResult = iota // nothing left to probe (or the settings forbid it)
	probeDone                       // a version was probed (or tried: a failure counts)
	probeStopped                    // interrupted by a playback, or the provider connection is busy: stand back
)

// probeNext is probeStep as a yes/no: whether a probe was made.
func (s *Server) probeNext(ctx context.Context) bool { return s.probeStep(ctx) == probeDone }

// probeStep checks one version (a film's, or an episode of a series' publication) of the first title that has one
// left. It answers probeDone when a probe was made, failed ones included (the next step follows soon), probeNone when
// nothing is left or the settings forbid it, probeStopped when the connection is busy or a playback stopped the probe.
func (s *Server) probeStep(ctx context.Context) probeResult {
	src := s.app.Source()
	if src == nil || !s.creditsSettings(ctx).allows(time.Now()) {
		return probeNone
	}
	cands, err := s.st.QualityCandidates(ctx, probeRecent, probeBatch, s.probeSkip())
	if err != nil {
		return probeNone
	}
	for _, c := range cands {
		if ctx.Err() != nil {
			return probeStopped
		}
		t, err := s.st.Get(ctx, c.TitleID)
		if err != nil || t == nil {
			continue
		}
		var targets []probeTarget
		if t.Kind == "movie" {
			targets = s.movieProbes(ctx, t)
		} else {
			targets = s.seriesProbes(ctx, t, src, c.Episode)
		}
		if len(targets) == 0 {
			if t.Kind != "movie" { // a movie with nothing left is left out by the query itself once checked
				s.setAside(t.ID)
			}
			continue
		}
		return s.probeVersion(ctx, src, t, targets[0])
	}
	return probeNone
}

// probeTarget is a version to probe: a movie stream, or an episode with the cached list it comes from.
type probeTarget struct {
	ref  source.Ref
	list *episodeList // episodes: the series' publication whose cached list holds it
}

// probeVersion probes one version on the provider connection, if it is free, and records what the file says (an
// episode exactly as when it is played: its list, its publication's sheet, the title's qualities). It answers
// probeDone when the probe was made, probeStopped when it could not be or was cut short.
func (s *Server) probeVersion(ctx context.Context, src source.Source, t *store.Title, target probeTarget) probeResult {
	ref := target.ref
	key := ref.Kind + ":" + ref.ID
	failed := false
	// One lease key per source, not per version: every lease given back as served leaves an entry that the provider's
	// counter discounts for accountLag, and a sweep of versions would pile them up, blinding the check that spots a
	// connection used outside Kinoria (ActiveCons - recentlyClosed >= max).
	sid := refSource(ref)
	err := s.withBackgroundLease(ctx, src, sid, fmt.Sprintf("%s%d", probeKeyPrefix, sid), "",
		fmt.Sprintf("la vérification de la qualité de « %s »", t.Name), func(j *learnJob) error {
			f, size, err := s.prober()(j.ctx, j.src, ref)
			// The provider's connection was used, however briefly, also when the probe was cut short or failed after
			// asking for the file: the playback that follows must not find the account full because its counter lags.
			j.served = probeServed(err)
			if j.ctx.Err() != nil {
				return j.ctx.Err() // a playback needs the connection: nothing is saved
			}
			if err != nil {
				slog.Debug("quality check failed", "title", t.ID, "ref", key, "err", err)
				failed = true
				return nil
			}
			if target.list != nil {
				s.episodeCheckedIn(ref, f, size, *target.list, true)
			} else {
				s.fileChecked(ref, f, size)
			}
			return nil
		})
	if err != nil {
		return probeStopped // the connection is busy, or a playback stopped the probe
	}
	s.markTried(ref)
	if failed {
		slog.Info("quality: version not probed", "title", t.Name, "ref", key)
	}
	return probeDone
}

// techChecked tells whether a stored technical sheet (JSON) was read from the file.
func techChecked(raw string) bool {
	var tc source.Tech
	return raw != "" && json.Unmarshal([]byte(raw), &tc) == nil && tc.Checked != 0
}

// setAside records a series with nothing left to probe: it is not looked at again before learnRecheck (a finished
// series' episode lists are not loaded at every step).
func (s *Server) setAside(id int64) {
	s.learning.mu.Lock()
	defer s.learning.mu.Unlock()
	if s.learning.probeSettled == nil {
		s.learning.probeSettled = map[int64]time.Time{}
	}
	s.learning.probeSettled[id] = time.Now()
}

// probeSkip returns the titles set aside less than learnRecheck ago (and forgets the older ones).
func (s *Server) probeSkip() []int64 {
	s.learning.mu.Lock()
	defer s.learning.mu.Unlock()
	var out []int64
	for id, at := range s.learning.probeSettled {
		if time.Since(at) >= learnRecheck {
			delete(s.learning.probeSettled, id)
			continue
		}
		out = append(out, id)
	}
	return out
}

// markTried records that a version was tried (not again before probeRetry).
func (s *Server) markTried(ref source.Ref) {
	s.learning.mu.Lock()
	defer s.learning.mu.Unlock()
	if s.learning.probeTried == nil {
		s.learning.probeTried = map[string]time.Time{}
	}
	for k, at := range s.learning.probeTried {
		if time.Since(at) >= probeRetry {
			delete(s.learning.probeTried, k)
		}
	}
	s.learning.probeTried[ref.Kind+":"+ref.ID] = time.Now()
}

// recentlyTried tells whether a version was tried less than probeRetry ago.
func (s *Server) recentlyTried(ref source.Ref) bool {
	s.learning.mu.Lock()
	defer s.learning.mu.Unlock()
	at, ok := s.learning.probeTried[ref.Kind+":"+ref.ID]
	return ok && time.Since(at) < probeRetry
}

// movieProbes returns the versions of a movie that nobody checked and that were not tried lately, in stream order.
func (s *Server) movieProbes(ctx context.Context, t *store.Title) []probeTarget {
	streams, err := s.st.Streams(ctx, t.ID)
	if err != nil {
		return nil
	}
	var out []probeTarget
	for _, st := range streams {
		if st.Kind != "movie" || techChecked(st.Tech) {
			continue
		}
		ref := source.Ref{Kind: "movie", ID: strconv.FormatInt(st.Key, 10), Container: st.Container}
		if !s.recentlyTried(ref) {
			out = append(out, probeTarget{ref: ref})
		}
	}
	return out
}

// seriesProbes returns the episodes to probe for a series, publication by publication (the main one first): the
// episode a profile is at (at: its id in the main publication), then one per season that has no checked episode yet.
func (s *Server) seriesProbes(ctx context.Context, t *store.Title, src source.Source, at int64) []probeTarget {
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
	var out []probeTarget
	for _, st := range streams {
		if st.Kind != "series" {
			continue
		}
		list := &episodeList{titleID: t.ID, key: st.Key} // as episodeStream: key 0 is the main publication's list
		if st.Key == t.SourceID {
			list.key = 0
		}
		for _, e := range episodesToProbe(load(st.Key), curSeason, curNumber) {
			if ref := episodeRef(&e); !s.recentlyTried(ref) {
				out = append(out, probeTarget{ref: ref, list: list})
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
