package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"time"

	"kinoria/internal/play"
	"kinoria/internal/source"
	"kinoria/internal/store"
)

// Opening and end credits. The file's chapters say it when they are named; otherwise an
// episode's audio, heard while it played (play.OnAudio), is compared with the other episodes of the series heard
// before: the stretch they share in their first ten minutes is the opening credits, the one they share up to their
// end the end credits. Nothing is shown while unknown.

const (
	introMin, introMax     = 15.0, 180.0 // seconds: shorter is a jingle, longer a repeated scene
	creditsMin, creditsMax = 10.0, 420.0
	compareWith            = 6 // episodes of the series compared with the one just heard
)

var (
	introChapter   = regexp.MustCompile(`(?i)^\s*(intro|introduction|opening|opening credits|ouverture|générique|generique|générique de début|op)\s*$`)
	creditsChapter = regexp.MustCompile(`(?i)(credits|crédits|générique de fin|generique de fin|ending|outro|^\s*ed\s*$)`)
)

// episodeHeard receives what was heard of an episode.
func (s *Server) episodeHeard(t source.Ref, a play.EpisodeAudio) {
	v, ok := s.episodeLists.Load(t.ID)
	if !ok {
		return
	}
	el := v.(episodeList)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	duration := s.episodeDuration(ctx, el, t.ID)
	// The end was heard: playback went up to the last minute.
	reachedEnd := duration > 0 && a.Heard >= float64(duration)-60

	if m, ok := chapterMarkers(a.Chapters, a.Heard); ok {
		if err := s.st.SetEpisodeMarkers(ctx, t.ID, m); err != nil {
			slog.Warn("credits: markers not saved", "err", err)
		}
	}
	h := store.HeardEpisode{UUID: t.ID, TailStart: a.TailStart}
	if a.Heard >= 60 {
		h.Head = a.Head
	}
	if reachedEnd {
		h.Tail = a.Tail
	}
	if len(h.Head) == 0 && len(h.Tail) == 0 {
		return
	}
	others, err := s.st.HeardEpisodes(ctx, el.titleID, t.ID, compareWith)
	if err != nil {
		return
	}
	if err := s.st.SaveHeardEpisode(ctx, el.titleID, h); err != nil {
		slog.Warn("credits: fingerprint not saved", "err", err)
		return
	}
	s.compareEpisodes(ctx, h, others)
}

// compareEpisodes looks for the opening and end credits an episode shares with others, and records them for both.
func (s *Server) compareEpisodes(ctx context.Context, h store.HeardEpisode, others []store.HeardEpisode) {
	intro, introFound := play.Match{}, false
	credits, creditsFound := 0.0, false
	for _, o := range others {
		if ctx.Err() != nil {
			return
		}
		if len(h.Head) > 0 && len(o.Head) > 0 {
			if m, ok := play.Common(h.Head, o.Head, introMin); ok && m.Length <= introMax {
				_ = s.st.SetEpisodeMarkers(ctx, o.UUID, store.Markers{IntroStart: m.StartB, IntroEnd: m.StartB + m.Length, CreditsStart: -1, Source: "audio"})
				if m.Length > intro.Length {
					intro, introFound = m, true
				}
			}
		}
		if len(h.Tail) > 0 && len(o.Tail) > 0 {
			if m, ok := play.Common(h.Tail, o.Tail, creditsMin); ok && m.Length <= creditsMax {
				tailEnd := h.TailStart + float64(len(h.Tail))*play.FingerprintHop
				oEnd := o.TailStart + float64(len(o.Tail))*play.FingerprintHop
				// End credits run to the end of the file (a short trailer for the next episode may follow).
				if h.TailStart+m.StartA+m.Length >= tailEnd-90 && o.TailStart+m.StartB+m.Length >= oEnd-90 {
					_ = s.st.SetEpisodeMarkers(ctx, o.UUID, store.Markers{IntroStart: -1, IntroEnd: -1, CreditsStart: o.TailStart + m.StartB, Source: "audio"})
					if !creditsFound || h.TailStart+m.StartA < credits {
						credits, creditsFound = h.TailStart+m.StartA, true
					}
				}
			}
		}
	}
	mk := store.NoMarkers
	mk.Source = "audio"
	if introFound {
		mk.IntroStart, mk.IntroEnd = intro.StartA, intro.StartA+intro.Length
	}
	if creditsFound {
		mk.CreditsStart = credits
	}
	if introFound || creditsFound {
		slog.Info("credits: found in the audio", "episode", h.UUID, "intro", introFound, "end credits", creditsFound)
		_ = s.st.SetEpisodeMarkers(ctx, h.UUID, mk)
	}
}

// chapterMarkers reads the opening and end credits from chapter titles (« Intro », « Générique », « Credits »…).
func chapterMarkers(chapters []play.Chapter, heard float64) (store.Markers, bool) {
	m := store.NoMarkers
	m.Source = "chapters"
	found := false
	for i, c := range chapters {
		length := c.End - c.Start
		switch {
		case introChapter.MatchString(c.Title) && c.Start < play.HeadSeconds && length >= 5 && length <= 300 &&
			(i < len(chapters)-1 || len(chapters) == 1):
			m.IntroStart, m.IntroEnd, found = c.Start, c.End, true
		// A credits chapter lasts: some files end on an empty « Credits » chapter at their very last second.
		case creditsChapter.MatchString(c.Title) && i > 0 && (heard <= 0 || c.Start > heard/2) && length >= creditsMin:
			m.CreditsStart, found = c.Start, true
		}
	}
	return m, found
}

// episodeDuration returns an episode's duration from its cached list (0 if unknown).
func (s *Server) episodeDuration(ctx context.Context, el episodeList, uuid string) int {
	var raw string
	if el.key == 0 {
		raw, _, _ = s.st.Episodes(ctx, el.titleID)
	} else {
		raw, _, _ = s.st.StreamEpisodes(ctx, el.key)
	}
	var eps []source.Episode
	if raw == "" || json.Unmarshal([]byte(raw), &eps) != nil {
		return 0
	}
	for _, e := range eps {
		if e.UUID == uuid {
			if e.Duration > 0 {
				return e.Duration
			}
			if e.Tech != nil {
				return e.Tech.Duration
			}
		}
	}
	return 0
}
