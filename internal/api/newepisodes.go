package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"kinoria/internal/source"
	"kinoria/internal/store"
)

// Ticket #289: "New episodes" row on the home page. After each catalogue sync, the followed series that the provider
// changed read their episode list again (a catalogue call, not a stream: the provider connection stays free); the
// episodes missing from the previous listing are recorded as new.

const (
	newEpisodesSize  = 20  // series in the row
	newEpisodesBatch = 200 // series read again after one sync
)

// noteNewEpisodes records the episodes of fresh missing from old. Nothing when there was no previous listing:
// every episode would look new.
func (s *Server) noteNewEpisodes(ctx context.Context, t *store.Title, old, fresh []source.Episode) {
	if len(old) == 0 {
		return
	}
	known := make(map[int64]bool, len(old))
	seen := make(map[episodeAt]bool, len(old))
	for _, e := range old {
		known[e.ID] = true
		if e.Number > 0 {
			seen[episodeAt{e.Season, e.Number}] = true
		}
	}
	var added []int64
	for _, e := range fresh {
		if !known[e.ID] && !seen[episodeAt{e.Season, e.Number}] { // an episode under another number is not new
			added = append(added, e.ID)
		}
	}
	if len(added) == 0 {
		return
	}
	if err := s.st.AddNewEpisodes(ctx, t.ID, added, time.Now()); err != nil {
		slog.Warn("new episodes", "title", t.Name, "err", err)
		return
	}
	slog.Info("new episodes", "title", t.Name, "episodes", len(added))
}

// afterSync starts reading the changed followed series again, unless the previous round is still running.
func (s *Server) afterSync(ctx context.Context) func(context.Context) {
	return func(context.Context) {
		if !s.refreshing.CompareAndSwap(false, true) {
			return
		}
		go func() {
			defer s.refreshing.Store(false)
			s.refreshFollowed(ctx)
		}()
	}
}

// refreshFollowed reads again the episodes of the followed series the provider changed since their last listing.
func (s *Server) refreshFollowed(ctx context.Context) {
	src := s.app.Source()
	if src == nil {
		return
	}
	ids, err := s.st.StaleFollowedSeries(ctx, newEpisodesBatch)
	if err != nil {
		slog.Warn("new episodes: followed series", "err", err)
		return
	}
	for _, v := range ids {
		if ctx.Err() != nil {
			return
		}
		id := v.ID
		t, err := s.st.Get(ctx, id)
		if err != nil || t == nil {
			continue
		}
		var cached []source.Episode
		if raw, _, err := s.st.Episodes(ctx, id); err == nil && raw != "" {
			_ = json.Unmarshal([]byte(raw), &cached)
		}
		if _, err := s.fetchEpisodes(ctx, t, src, cached); err != nil {
			slog.Warn("new episodes: episodes", "title", t.Name, "err", err)
			continue
		}
		if err := s.st.SeriesChecked(ctx, id, v.Modified); err != nil {
			slog.Warn("new episodes: series checked", "title", t.Name, "err", err)
		}
	}
}

// newEpisodeItem: a thumbnail of the row — the first new episode not watched, and how many there are.
type newEpisodeItem struct {
	Title   store.Title    `json:"title"`
	Episode source.Episode `json:"episode"`
	Count   int            `json:"count"`
	FoundAt int64          `json:"foundAt"` // milliseconds
}

// newEpisodes: GET /api/profiles/{pid}/new-episodes — followed series with episodes the provider added in the last
// 30 days and the profile has not finished; the most recent first. Read from the cache: no provider call.
func (s *Server) newEpisodes(w http.ResponseWriter, r *http.Request) {
	pid, ok := s.ownedProfile(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	found, err := s.st.NewEpisodes(ctx, pid, time.Now().Add(-store.NewEpisodesAge))
	if err != nil {
		fail(w, err)
		return
	}
	// Per series, in row order (most recent find first), its new episodes.
	var order []int64
	bySeries := map[int64]map[int64]int64{} // series → episode → found at
	for _, n := range found {
		if bySeries[n.TitleID] == nil {
			bySeries[n.TitleID] = map[int64]int64{}
			order = append(order, n.TitleID)
		}
		bySeries[n.TitleID][n.Episode] = n.FoundAt
	}
	titles, err := s.st.GetMany(ctx, order)
	if err != nil {
		fail(w, err)
		return
	}
	titles = s.viewer(r).filter(titles)
	s.markNew(ctx, titles)
	byID := make(map[int64]store.Title, len(titles))
	for _, t := range titles {
		byID[t.ID] = t
	}
	out := []newEpisodeItem{}
	for _, id := range order {
		t, ok := byID[id]
		if !ok || len(out) >= newEpisodesSize {
			continue
		}
		eps := s.cachedEpisodes(r, &t)
		item := newEpisodeItem{Title: t}
		for _, e := range eps { // series order: the first new episode is the one to watch
			at, isNew := bySeries[id][e.ID]
			if !isNew {
				continue
			}
			if item.Count == 0 {
				item.Episode = episodeView(&t, e)
			}
			item.Count++
			item.FoundAt = max(item.FoundAt, at*1000)
		}
		if item.Count > 0 {
			out = append(out, item)
		}
	}
	writeJSON(w, out)
}

// episodeAt: what an episode is, whatever its number at the provider.
type episodeAt struct{ season, number int }

// renumberedEpisodes finds the episodes of a series that the provider now gives under another number (uploaded again,
// other main publication): old number to new one, by season and episode. Left out: those without an episode number, or
// with several candidates.
func renumberedEpisodes(old, fresh []source.Episode) map[int64]int64 {
	kept := make(map[int64]bool, len(fresh))
	at := make(map[episodeAt][]int64, len(fresh))
	for _, e := range fresh {
		kept[e.ID] = true
		if e.Number > 0 {
			k := episodeAt{e.Season, e.Number}
			at[k] = append(at[k], e.ID)
		}
	}
	ids := map[int64]int64{}
	for _, e := range old {
		if kept[e.ID] || e.Number <= 0 {
			continue
		}
		if c := at[episodeAt{e.Season, e.Number}]; len(c) == 1 {
			ids[e.ID] = c[0]
		}
	}
	return ids
}
