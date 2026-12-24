package api

import (
	"context"
	"log/slog"
	"time"

	"kinoria/internal/play"
	"kinoria/internal/source"
)

// Audio measures of episodes, taken while they play (play.OnMeasures): kept as they come, and counted for the
// administration.

// measuresHeard receives a batch of per-second measures of an episode.
func (s *Server) measuresHeard(t source.Ref, container string, from int, vectors []byte) {
	v, ok := s.episodeLists.Load(t.ID)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.st.SaveMeasures(ctx, t.ID, v.(episodeList).titleID, play.MeasureSchema, play.MeasureSize, container, from, vectors); err != nil {
		slog.Warn("credits: measures not saved", "err", err)
	}
}

// purgeMeasures drops the measures taken by an earlier way of measuring.
func (s *Server) purgeMeasures(ctx context.Context) {
	if err := s.st.PurgeMeasures(ctx, play.MeasureSchema); err != nil {
		slog.Warn("credits: old measures not purged", "err", err)
	}
}

// creditsCensus: what is known about episodes' credits, as GET /api/admin/credits gives it.
type creditsCensus struct {
	Markers          map[string]int `json:"markers"` // episodes with markers, by source
	SeasonsLearned   int            `json:"seasonsLearned"`
	SeasonsChaptered int            `json:"seasonsChaptered"`
	Heard            map[string]int `json:"heard"` // episodes measured, by container
	HeardSeconds     int64          `json:"heardSeconds"`
}

// census returns the census, empty if it cannot be read: the page does without it.
func (s *Server) census(ctx context.Context) creditsCensus {
	c, err := s.st.CreditsCensus(ctx, play.MeasureSchema)
	if err != nil {
		slog.Warn("credits: census not read", "err", err)
		return creditsCensus{Markers: map[string]int{}, Heard: map[string]int{}}
	}
	return creditsCensus(c)
}
