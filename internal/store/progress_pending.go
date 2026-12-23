package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

// Playback positions and "watched" kept when the provider account changes, or when a title leaves the catalogue (gone
// for one sync, excluded, known under another identity), like My List: set
// aside with what identifies the title from one source to another (TMDb ID, name, year) and, for an episode, its
// season and number (the provider's episode ID changes with the account), then reattached. A movie is reattached
// at the sync; an episode when the series' episode list is known (first opening of the series).

const progressPendingSchema = `CREATE TABLE IF NOT EXISTS progress_pending (
	profile_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
	kind       TEXT    NOT NULL,
	tmdb_id    TEXT    NOT NULL DEFAULT '',
	name       TEXT    NOT NULL,
	year       INTEGER NOT NULL DEFAULT 0,
	season     INTEGER NOT NULL DEFAULT 0,
	number     INTEGER NOT NULL DEFAULT 0,
	position_s INTEGER NOT NULL,
	duration_s INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	pended_at  INTEGER NOT NULL,
	PRIMARY KEY (profile_id, kind, tmdb_id, name, year, season, number)
)`

// episodeRef: season and number of an episode, from a series' cached episode list.
type episodeRef struct{ season, number int }

// episodeMap reads the cached episode list (JSON): provider ID → season and number.
func episodeMap(raw string) map[string]episodeRef {
	var eps []struct {
		ID     int64 `json:"id"`
		Season int   `json:"season"`
		Number int   `json:"number"`
	}
	m := map[string]episodeRef{}
	if raw == "" || json.Unmarshal([]byte(raw), &eps) != nil {
		return m
	}
	for _, e := range eps {
		m[strconv.FormatInt(e.ID, 10)] = episodeRef{e.Season, e.Number}
	}
	return m
}

// orphanTitles: the titles (t) of a type left without any publication.
const orphanTitles = `t.kind = ? AND NOT EXISTS (SELECT 1 FROM streams WHERE streams.title_id = t.id)`

// pendUserData sets aside the playback positions and My List of the titles matching where (on t, a constant
// condition), before those titles are deleted: RelinkProgress and RelinkMyList give them back. as: the title they now
// belong to, whose identity is recorded instead of their own (0: their own).
func pendUserData(ctx context.Context, tx *sql.Tx, as int64, where string, args ...any) error {
	if err := pendProgress(ctx, tx, as, where, args...); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO mylist_pending (profile_id, kind, tmdb_id, name, year, added_at, pended_at)
		SELECT m.profile_id, n.kind, n.tmdb_id, n.name, n.year, m.added_at, unixepoch()
		FROM mylist m JOIN titles t ON t.id = m.title_id JOIN titles n ON n.id = CASE WHEN ? > 0 THEN ? ELSE t.id END
		WHERE `+where, append([]any{as, as}, args...)...) // #nosec G202 -- where is a constant of this package, values are bound
	return err
}

// moveUserData hands the positions and My List of a title that has lost its last publication to the title that took it
// over. They go through the set-aside tables: the episodes of a series do not have the same numbers in both.
func moveUserData(ctx context.Context, tx *sql.Tx, from, to int64) error {
	if err := pendUserData(ctx, tx, to, `t.id = ?`, from); err != nil {
		return err
	}
	for _, q := range []string{`DELETE FROM progress WHERE title_id = ?`, `DELETE FROM mylist WHERE title_id = ?`} {
		if _, err := tx.ExecContext(ctx, q, from); err != nil {
			return err
		}
	}
	return nil
}

// RemapEpisodes moves a series' positions and new-episode marks to the episodes' new numbers at the provider (ids: old
// number to new one). A more recent position already saved under the new number wins.
func (s *Store) RemapEpisodes(ctx context.Context, title int64, ids map[int64]int64) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	type position struct {
		profile, pos, dur, updated int64
		episode                    string
	}
	var positions []position
	type mark struct{ episode, found int64 }
	var marks []mark
	// Everything is taken out before being put back: a new number may be another episode's old one.
	for from, to := range ids {
		old, now := strconv.FormatInt(from, 10), strconv.FormatInt(to, 10)
		rows, err := tx.QueryContext(ctx, `DELETE FROM progress WHERE title_id = ? AND episode_key = ?
			RETURNING profile_id, position_s, duration_s, updated_at`, title, old)
		if err != nil {
			return err
		}
		for rows.Next() {
			p := position{episode: now}
			if err := rows.Scan(&p.profile, &p.pos, &p.dur, &p.updated); err != nil {
				rows.Close()
				return err
			}
			positions = append(positions, p)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		m := mark{episode: to}
		err = tx.QueryRowContext(ctx, `DELETE FROM new_episodes WHERE title_id = ? AND episode_id = ? RETURNING found_at`, title, from).Scan(&m.found)
		if err == nil {
			marks = append(marks, m)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	for _, p := range positions {
		if _, err := tx.ExecContext(ctx, `INSERT INTO progress (profile_id, title_id, episode_key, position_s, duration_s, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (profile_id, title_id, episode_key) DO UPDATE SET position_s = excluded.position_s,
				duration_s = excluded.duration_s, updated_at = excluded.updated_at
			WHERE excluded.updated_at > progress.updated_at`, p.profile, title, p.episode, p.pos, p.dur, p.updated); err != nil {
			return err
		}
	}
	for _, m := range marks {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO new_episodes (title_id, episode_id, found_at) VALUES (?, ?, ?)`,
			title, m.episode, m.found); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// pendProgress is the playback positions' part of pendUserData.
func pendProgress(ctx context.Context, tx *sql.Tx, as int64, where string, args ...any) error {
	rows, err := tx.QueryContext(ctx, `SELECT p.profile_id, n.kind, n.tmdb_id, n.name, n.year, t.episodes, p.episode_key,
		p.position_s, p.duration_s, p.updated_at FROM progress p JOIN titles t ON t.id = p.title_id
		JOIN titles n ON n.id = CASE WHEN ? > 0 THEN ? ELSE t.id END WHERE `+where, append([]any{as, as}, args...)...) // #nosec G202 -- where is a constant of this package, values are bound
	if err != nil {
		return err
	}
	type row struct {
		profile                    int64
		kind, tmdb, name, eps, key string
		year, pos, dur             int64
		updated                    int64
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.profile, &r.kind, &r.tmdb, &r.name, &r.year, &r.eps, &r.key, &r.pos, &r.dur, &r.updated); err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	maps := map[string]map[string]episodeRef{}
	now := time.Now().Unix()
	for _, r := range all {
		var ref episodeRef
		if r.key != "" {
			m, ok := maps[r.eps]
			if !ok {
				m = episodeMap(r.eps)
				maps[r.eps] = m
			}
			if ref, ok = m[r.key]; !ok {
				continue // unknown episode (list never loaded): impossible to find at the other provider
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO progress_pending
			(profile_id, kind, tmdb_id, name, year, season, number, position_s, duration_s, updated_at, pended_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.profile, r.kind, r.tmdb, r.name, r.year, ref.season, ref.number, r.pos, r.dur, r.updated, now); err != nil {
			return err
		}
	}
	return nil
}

// RelinkProgress reattaches the set-aside positions to the titles of the new catalog: movies right away, episodes
// once their series' episode list is cached. Entries without a match wait 30 days at most.
func (s *Store) RelinkProgress(ctx context.Context) (int64, error) {
	type pending struct {
		rowid, profile, year, pos, dur, updated int64
		season, number                          int
		kind, tmdb, name                        string
	}
	rows, err := s.db.QueryContext(ctx, `SELECT rowid, profile_id, kind, tmdb_id, name, year, season, number,
		position_s, duration_s, updated_at FROM progress_pending`)
	if err != nil {
		return 0, err
	}
	var todo []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.rowid, &p.profile, &p.kind, &p.tmdb, &p.name, &p.year, &p.season, &p.number, &p.pos, &p.dur, &p.updated); err != nil {
			rows.Close()
			return 0, err
		}
		todo = append(todo, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var linked int64
	for _, p := range todo {
		id, err := s.matchTitle(ctx, p.kind, p.tmdb, p.name, p.year)
		if err != nil {
			return linked, err
		}
		if id == 0 {
			continue
		}
		key := ""
		if p.season != 0 || p.number != 0 {
			var raw string
			if err := s.db.QueryRowContext(ctx, `SELECT episodes FROM titles WHERE id = ?`, id).Scan(&raw); err != nil {
				return linked, err
			}
			for epID, ref := range episodeMap(raw) {
				if ref.season == p.season && ref.number == p.number {
					key = epID
					break
				}
			}
			if key == "" {
				continue // episode list not loaded yet (or episode missing): we will retry
			}
		}
		// A more recent position already saved on the new catalog wins.
		if _, err := s.db.ExecContext(ctx, `INSERT INTO progress (profile_id, title_id, episode_key, position_s, duration_s, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (profile_id, title_id, episode_key) DO UPDATE SET position_s = excluded.position_s,
				duration_s = excluded.duration_s, updated_at = excluded.updated_at
			WHERE excluded.updated_at > progress.updated_at`, p.profile, id, key, p.pos, p.dur, p.updated); err != nil {
			return linked, err
		}
		if _, err := s.db.ExecContext(ctx, `DELETE FROM progress_pending WHERE rowid = ?`, p.rowid); err != nil {
			return linked, err
		}
		linked++
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM progress_pending WHERE pended_at < ?`, time.Now().Add(-30*24*time.Hour).Unix())
	return linked, err
}
