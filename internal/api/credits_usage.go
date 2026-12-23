package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"sort"
	"time"

	"kinoria/internal/source"
	"kinoria/internal/store"
)

// Markers corrected by how the episodes are watched (ticket #273). The players report what the viewer does around
// the credits; an episode's markers are corrected when several viewings agree, and a gap found on several episodes of
// a season is applied to its other episodes learned ahead.
//
// What a viewing says:
//   - end credits: the viewer leaves the episode, goes to the next one or jumps to its very end, in its last ten
//     minutes, at the earliest of these moments (watching to the end says nothing);
//   - opening credits: a jump forward of 10 s to 3 min 20 in the first ten minutes covers them (from where it starts
//     to where it lands), as does "Skip intro".

const (
	usageViews      = 2               // viewings that must agree before an episode's marker is corrected
	usageSeasonEps  = 3               // episodes that must agree on a gap before it is applied to a season
	usageAgree      = 10.0            // seconds within which viewings agree
	usageMinChange  = 5.0             // a marker this close to how it is watched is left as it is
	usageViewGap    = 6 * time.Hour   // events this far apart belong to different viewings
	usageCreditsWin = 600.0           // end credits are looked for in the last ten minutes
	usageIntroWin   = 600.0           // opening credits in the first ten minutes
	usageMinJump    = 10.0            // a shorter jump forward is not skipping the opening credits
	usageMaxJump    = introMax + 20.0 // a longer one skips more than them
)

type creditsEventIn struct {
	Title    int64   `json:"title"`
	UUID     string  `json:"uuid"`   // the episode's file (the version played): its markers' key
	Season   int     `json:"season"` // its season
	Kind     string  `json:"kind"`
	At       float64 `json:"at"`
	Target   float64 `json:"target"`
	Duration float64 `json:"duration"`
}

var creditsEventKinds = []string{store.EventLeave, store.EventSeek, store.EventSkipIntro, store.EventSkipCredits}

// creditsEvent: POST /api/profiles/{pid}/credits-events — what the viewer did around the credits of an episode.
func (s *Server) creditsEvent(w http.ResponseWriter, r *http.Request) {
	pid, ok := s.ownedProfile(w, r)
	if !ok {
		return
	}
	var in creditsEventIn
	if !readJSON(w, r, &in) {
		return
	}
	bad := func(v float64) bool { return math.IsNaN(v) || math.IsInf(v, 0) || v < -1 || v > 1e6 }
	if in.UUID == "" || len(in.UUID) > 64 || in.Title <= 0 || in.Season < 0 || !slices.Contains(creditsEventKinds, in.Kind) ||
		bad(in.At) || bad(in.Target) || bad(in.Duration) || in.At < 0 {
		http.Error(w, "événement invalide", http.StatusBadRequest)
		return
	}
	// The markers are shared by all accounts: only an episode that exists, of a series this one may watch.
	if t, err := s.st.Get(r.Context(), in.Title); err != nil || t == nil || t.Kind != "series" || !s.viewer(r).allows(t) ||
		!s.isEpisodeOf(r, t, in.UUID) {
		http.NotFound(w, r)
		return
	}
	e := store.CreditsEvent{UUID: in.UUID, TitleID: in.Title, Season: in.Season, ProfileID: pid, Kind: in.Kind,
		At: in.At, Target: in.Target, Duration: in.Duration}
	if err := s.st.AddCreditsEvent(r.Context(), e); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
	// The correction does not keep the player waiting, nor stops when its request ends.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
	go func() {
		defer cancel()
		s.correctFromUsage(ctx, in.Title, in.Season, in.UUID)
	}()
}

// isEpisodeOf tells whether uuid is an episode of t, in any of its publications, from the lists already read.
func (s *Server) isEpisodeOf(r *http.Request, t *store.Title, uuid string) bool {
	if v, ok := s.episodeLists.Load(uuid); ok && v.(episodeList).titleID == t.ID {
		return true
	}
	in := func(eps []source.Episode) bool {
		return slices.ContainsFunc(eps, func(e source.Episode) bool { return e.UUID == uuid })
	}
	if in(s.cachedEpisodes(r, t)) {
		return true
	}
	sts, err := s.st.Streams(r.Context(), t.ID)
	if err != nil {
		return false
	}
	for _, st := range sts {
		var eps []source.Episode
		if raw, _, err := s.st.StreamEpisodes(r.Context(), st.Key); err == nil && raw != "" && json.Unmarshal([]byte(raw), &eps) == nil && in(eps) {
			return true
		}
	}
	return false
}

// viewing is what one viewing says of an episode: where its end credits and its opening credits are (-1: nothing).
type viewing struct {
	credits              float64
	introStart, introEnd float64
}

// viewingsOf splits an episode's events into viewings (by profile, events close in time) and reads each.
func viewingsOf(events []store.CreditsEvent) []viewing {
	sort.SliceStable(events, func(i, j int) bool {
		if events[i].ProfileID != events[j].ProfileID {
			return events[i].ProfileID < events[j].ProfileID
		}
		return events[i].Created.Before(events[j].Created)
	})
	var out []viewing
	for i := 0; i < len(events); {
		j := i + 1
		for j < len(events) && events[j].ProfileID == events[i].ProfileID && events[j].Created.Sub(events[j-1].Created) < usageViewGap {
			j++
		}
		out = append(out, readViewing(events[i:j]))
		i = j
	}
	return out
}

func readViewing(events []store.CreditsEvent) viewing {
	v := viewing{credits: -1, introStart: -1, introEnd: -1}
	for _, e := range events {
		dur := e.Duration
		switch e.Kind {
		case store.EventLeave, store.EventSkipCredits:
			if dur > 0 && e.At >= dur-usageCreditsWin && e.At <= dur-5 && (v.credits < 0 || e.At < v.credits) {
				v.credits = e.At
			}
		case store.EventSeek:
			jump := e.Target - e.At
			switch {
			case dur > 0 && e.At >= dur-usageCreditsWin && e.Target >= dur-30 && jump > 0:
				if v.credits < 0 || e.At < v.credits {
					v.credits = e.At
				}
			case e.At <= usageIntroWin && jump >= usageMinJump && jump <= usageMaxJump && v.introStart < 0:
				v.introStart, v.introEnd = e.At, e.Target
			}
		case store.EventSkipIntro:
			if e.At <= usageIntroWin && e.Target > e.At && e.Target-e.At <= usageMaxJump && v.introStart < 0 {
				v.introStart, v.introEnd = e.At, e.Target
			}
		}
	}
	return v
}

// agreed returns the value several viewings agree on (the median of the largest group within usageAgree of each
// other), if at least usageViews of them do and they are most of those that say something.
func agreed(values []float64) (float64, bool) {
	if len(values) < usageViews {
		return 0, false
	}
	sort.Float64s(values)
	bestI, bestN := 0, 0
	for i := range values {
		n := 0
		for j := i; j < len(values) && values[j]-values[i] <= usageAgree; j++ {
			n++
		}
		if n > bestN {
			bestI, bestN = i, n
		}
	}
	if bestN < usageViews || 2*bestN < len(values) {
		return 0, false
	}
	group := values[bestI : bestI+bestN]
	return group[len(group)/2], true
}

// watchedMarkers returns what the viewings of an episode agree on (-1: nothing).
func watchedMarkers(views []viewing) store.Markers {
	m := store.NoMarkers
	var credits, starts, ends []float64
	for _, v := range views {
		if v.credits >= 0 {
			credits = append(credits, v.credits)
		}
		if v.introStart >= 0 {
			starts, ends = append(starts, v.introStart), append(ends, v.introEnd)
		}
	}
	if c, ok := agreed(credits); ok {
		m.CreditsStart = c
	}
	if e, ok := agreed(ends); ok {
		if st, ok := agreed(starts); ok && st < e {
			m.IntroStart, m.IntroEnd = st, e
		}
	}
	return m
}

// correctFromUsage corrects an episode's markers from how it was watched, then its season's gap.
func (s *Server) correctFromUsage(ctx context.Context, titleID int64, season int, uuid string) {
	events, err := s.st.CreditsEvents(ctx, uuid)
	if err != nil {
		return
	}
	watched := watchedMarkers(viewingsOf(events))
	if watched.IntroStart < 0 && watched.CreditsStart < 0 {
		return
	}
	cur, err := s.st.EpisodeMarkers(ctx, uuid)
	if err != nil {
		return
	}
	next, changed := cur, false
	if watched.CreditsStart >= 0 && (cur.CreditsStart < 0 || math.Abs(watched.CreditsStart-cur.CreditsStart) > usageMinChange) {
		next.CreditsStart, changed = watched.CreditsStart, true
	}
	if watched.IntroStart >= 0 && (cur.IntroEnd < 0 || math.Abs(watched.IntroEnd-cur.IntroEnd) > usageMinChange ||
		math.Abs(watched.IntroStart-cur.IntroStart) > usageMinChange) {
		next.IntroStart, next.IntroEnd, changed = watched.IntroStart, watched.IntroEnd, true
	}
	if changed {
		next.Source = store.MarkersWatched
		if err := s.st.ReplaceEpisodeMarkers(ctx, uuid, next); err != nil {
			slog.Warn("credits: correction not saved", "err", err)
			return
		}
		slog.Info("credits: markers corrected by use", "episode", uuid, "intro", next.IntroEnd, "credits", next.CreditsStart)
	}
	s.correctSeason(ctx, titleID, season)
}

// correctSeason applies to a season's episodes learned ahead the gap several of its watched episodes agree on.
func (s *Server) correctSeason(ctx context.Context, titleID int64, season int) {
	learned, err := s.st.LearnedValuesOf(ctx, titleID, season)
	if err != nil || len(learned) == 0 {
		return
	}
	uuids, err := s.st.SeasonEpisodesWithEvents(ctx, titleID, season)
	if err != nil {
		return
	}
	var dIntro, dCredits []float64
	for _, u := range uuids {
		l, ok := learned[u]
		if !ok {
			continue
		}
		events, err := s.st.CreditsEvents(ctx, u)
		if err != nil {
			continue
		}
		w := watchedMarkers(viewingsOf(events))
		if w.CreditsStart >= 0 && l.Credits >= 0 {
			dCredits = append(dCredits, w.CreditsStart-l.Credits)
		}
		if w.IntroEnd >= 0 && l.IntroEnd >= 0 {
			dIntro = append(dIntro, w.IntroEnd-l.IntroEnd)
		}
	}
	off := store.SeasonOffsets{Intro: seasonGap(dIntro), Credits: seasonGap(dCredits)}
	if off == s.st.SeasonOffsetsOf(ctx, titleID, season) {
		return
	}
	if err := s.st.SetSeasonOffsets(ctx, titleID, season, off); err != nil {
		return
	}
	current, err := s.st.LearnedEpisodesOf(ctx, titleID, season)
	if err != nil {
		return
	}
	for u, m := range current {
		l := learned[u]
		if m.Source != store.MarkersLearned {
			continue // corrected by its own viewings, or read from its chapters
		}
		base := m
		if l.IntroEnd >= 0 && m.IntroEnd >= 0 {
			base.IntroStart, base.IntroEnd = m.IntroStart-(m.IntroEnd-l.IntroEnd), l.IntroEnd
		}
		if l.Credits >= 0 && m.CreditsStart >= 0 {
			base.CreditsStart = l.Credits
		}
		_ = s.st.ReplaceEpisodeMarkers(ctx, u, withOffsets(base, off))
	}
	slog.Info("credits: season gap applied", "series", titleID, "season", season, "intro", off.Intro, "credits", off.Credits)
}

// seasonGap returns the gap usageSeasonEps episodes or more agree on (0: none, or too small to matter).
func seasonGap(gaps []float64) float64 {
	if len(gaps) < usageSeasonEps {
		return 0
	}
	sort.Float64s(gaps)
	bestI, bestN := 0, 0
	for i := range gaps {
		n := 0
		for j := i; j < len(gaps) && gaps[j]-gaps[i] <= usageAgree; j++ {
			n++
		}
		if n > bestN {
			bestI, bestN = i, n
		}
	}
	if bestN < usageSeasonEps || 2*bestN < len(gaps) {
		return 0
	}
	g := gaps[bestI+bestN/2]
	if math.Abs(g) < usageMinChange {
		return 0
	}
	return g
}

// withOffsets moves learned markers by a season's gaps.
func withOffsets(m store.Markers, o store.SeasonOffsets) store.Markers {
	if m.IntroStart >= 0 && o.Intro != 0 {
		m.IntroStart, m.IntroEnd = max(0, m.IntroStart+o.Intro), max(0, m.IntroEnd+o.Intro)
	}
	if m.CreditsStart >= 0 && o.Credits != 0 {
		m.CreditsStart = max(0, m.CreditsStart+o.Credits)
	}
	return m
}
