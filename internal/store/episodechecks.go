package store

import (
	"context"
	"strings"
	"time"
)

// Ticket #287: technical sheets of episodes read from their file. The cached episode lists are replaced whenever the
// provider is asked again; these sheets outlive them, keyed by the episode's stream id (UUID).

const episodeChecksSchema = `CREATE TABLE IF NOT EXISTS episode_checks (
	episode_uuid TEXT PRIMARY KEY,
	tech         TEXT NOT NULL,              -- source.Tech as JSON
	checked_at   INTEGER NOT NULL            -- Unix seconds
)`

// SetEpisodeCheck records the sheet read from an episode's file; a later one replaces an earlier one.
func (s *Store) SetEpisodeCheck(ctx context.Context, uuid, tech string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO episode_checks (episode_uuid, tech, checked_at) VALUES (?, ?, ?)
ON CONFLICT (episode_uuid) DO UPDATE SET tech = excluded.tech, checked_at = excluded.checked_at`, uuid, tech, at.Unix())
	return err
}

// EpisodeChecks returns the recorded sheets (JSON) of the given episodes, keyed by UUID; unchecked ones are absent.
func (s *Store) EpisodeChecks(ctx context.Context, uuids []string) (map[string]string, error) {
	out := map[string]string{}
	for len(uuids) > 0 { // by batches, under SQLite's variable limit
		n := min(len(uuids), 500)
		batch := uuids[:n]
		uuids = uuids[n:]
		args := make([]any, len(batch))
		for i, u := range batch {
			args[i] = u
		}
		rows, err := s.db.QueryContext(ctx, `SELECT episode_uuid, tech FROM episode_checks WHERE episode_uuid IN (?`+ // #nosec G202 -- placeholders only
			strings.Repeat(",?", len(batch)-1)+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var u, t string
			if err := rows.Scan(&u, &t); err != nil {
				rows.Close()
				return nil, err
			}
			out[u] = t
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}
