package store

import (
	"context"
	"time"
)

// Ticket #289: episodes the provider added to a series after Kinoria first listed its episodes. The home page shows
// them, for the series a profile follows (started, or in My List), until they are watched or grow old.

const newEpisodesSchema = `CREATE TABLE IF NOT EXISTS new_episodes (
	title_id   INTEGER NOT NULL REFERENCES titles(id) ON DELETE CASCADE,
	episode_id INTEGER NOT NULL,             -- episode id at the source (progress.episode_key)
	found_at   INTEGER NOT NULL,             -- when Kinoria first saw it (Unix seconds)
	PRIMARY KEY (title_id, episode_id)
)`

// NewEpisodesAge: how long an episode stays new.
const NewEpisodesAge = 30 * 24 * time.Hour

// NewEpisode is an episode found after the series' first listing.
type NewEpisode struct {
	TitleID int64
	Episode int64
	FoundAt int64 // Unix seconds
}

// AddNewEpisodes records episodes found at the given date; an episode already recorded keeps its first date.
// Episodes older than NewEpisodesAge are forgotten on the way.
func (s *Store) AddNewEpisodes(ctx context.Context, title int64, episodes []int64, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM new_episodes WHERE found_at < ?`, at.Add(-NewEpisodesAge).Unix()); err != nil {
		return err
	}
	for _, e := range episodes {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO new_episodes (title_id, episode_id, found_at) VALUES (?, ?, ?)`,
			title, e, at.Unix()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// followed: series a profile follows — started (a position saved) or in My List.
const followed = `(EXISTS (SELECT 1 FROM progress p WHERE p.profile_id = ? AND p.title_id = t.id)
	OR EXISTS (SELECT 1 FROM mylist m WHERE m.profile_id = ? AND m.title_id = t.id))`

// NewEpisodes returns the new episodes, found since the given date, of the series the profile follows, that the
// profile has not finished; most recent first.
func (s *Store) NewEpisodes(ctx context.Context, profile int64, since time.Time) ([]NewEpisode, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT n.title_id, n.episode_id, n.found_at, coalesce(p.position_s, 0), coalesce(p.duration_s, 0)
FROM new_episodes n JOIN titles t ON t.id = n.title_id
LEFT JOIN progress p ON p.profile_id = ? AND p.title_id = n.title_id AND p.episode_key = CAST(n.episode_id AS TEXT)
WHERE n.found_at >= ? AND t.kind = 'series' AND `+followed+`
ORDER BY n.found_at DESC, n.title_id, n.episode_id`, profile, since.Unix(), profile, profile)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NewEpisode
	for rows.Next() {
		var n NewEpisode
		var pos, dur int
		if err := rows.Scan(&n.TitleID, &n.Episode, &n.FoundAt, &pos, &dur); err != nil {
			return nil, err
		}
		if !Finished(pos, dur) {
			out = append(out, n)
		}
	}
	return out, rows.Err()
}

// StaleSeries is a followed series to read again, with the provider's last_modified that made it stale.
type StaleSeries struct {
	ID       int64
	Modified int64
}

// StaleFollowedSeries returns the series followed by at least one profile whose episodes were already listed once,
// and that the provider changed since (its last_modified is later than the listing, and was not already handled:
// a provider clock ahead of ours would otherwise have the series read again at every sync). Most recently changed
// first.
func (s *Store) StaleFollowedSeries(ctx context.Context, limit int) ([]StaleSeries, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.id, st.modified_at FROM titles t JOIN streams st ON st.kind = 'series' AND st.stream_key = t.source_id
WHERE t.kind = 'series' AND t.episodes_at > 0 AND st.modified_at > t.episodes_at AND st.modified_at <> t.episodes_modified
AND (EXISTS (SELECT 1 FROM progress p WHERE p.title_id = t.id) OR EXISTS (SELECT 1 FROM mylist m WHERE m.title_id = t.id))
ORDER BY st.modified_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StaleSeries
	for rows.Next() {
		var v StaleSeries
		if err := rows.Scan(&v.ID, &v.Modified); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// SeriesChecked records the provider's last_modified a series was read again for.
func (s *Store) SeriesChecked(ctx context.Context, id, modified int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE titles SET episodes_modified = ? WHERE id = ?`, modified, id)
	return err
}
