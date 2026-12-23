package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Multiple providers. Source #1 is the account set in the server settings (wizard,
// "Server" panel); the additional sources (#2, 3…) are in the sources_extra table.
//
// Stream IDs kept in the database (publications, channels) carry their source: key = (n − 1) × 2⁴⁰ +
// ID at the provider. For source #1, the key is the provider's ID, unchanged: My List,
// positions, favorites and history from before remain valid.

// SourceShift: shift of the source number in a stream key.
const SourceShift = 40

// EncodeKey builds the key of a stream from source sid (#1, 2…).
func EncodeKey(sid, key int64) int64 {
	if sid <= 1 {
		return key
	}
	return (sid-1)<<SourceShift | key
}

// DecodeKey returns the source (#1, 2…) and the provider's ID of a stream key.
func DecodeKey(k int64) (sid, key int64) {
	return k>>SourceShift + 1, k & (1<<SourceShift - 1)
}

// KeyRange: stream keys of source sid, bounds included (per-source purges).
func KeyRange(sid int64) (lo, hi int64) {
	return EncodeKey(sid, 0), EncodeKey(sid, 1<<SourceShift-1)
}

// ExtraSource: an additional source.
type ExtraSource struct {
	ID         int64  `json:"id"`
	Kind       string `json:"kind"` // xtream | m3u
	Name       string `json:"name"`
	URL        string `json:"url"`
	Username   string `json:"username,omitempty"`
	Password   string `json:"-"`
	UserAgent  string `json:"userAgent,omitempty"`
	MaxStreams int    `json:"maxStreams,omitempty"` // simultaneous connections; 0: the account's (Xtream) or 1 (M3U)
	Position   int    `json:"position"`             // preference order (smallest first)
	Enabled    bool   `json:"enabled"`
}

const sourcesSchema = `CREATE TABLE IF NOT EXISTS sources_extra (
	id          INTEGER PRIMARY KEY,
	kind        TEXT    NOT NULL,
	name        TEXT    NOT NULL,
	url         TEXT    NOT NULL,
	username    TEXT    NOT NULL DEFAULT '',
	password    TEXT    NOT NULL DEFAULT '',
	user_agent  TEXT    NOT NULL DEFAULT '',
	max_streams INTEGER NOT NULL DEFAULT 0,
	position    INTEGER NOT NULL DEFAULT 0,
	enabled     INTEGER NOT NULL DEFAULT 1,
	created_at  INTEGER NOT NULL
)`

// ExtraSources returns the additional sources, in preference order.
func (s *Store) ExtraSources(ctx context.Context) ([]ExtraSource, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, name, url, username, password, user_agent, max_streams, position, enabled
		FROM sources_extra ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ExtraSource{}
	for rows.Next() {
		var x ExtraSource
		if err := rows.Scan(&x.ID, &x.Kind, &x.Name, &x.URL, &x.Username, &x.Password, &x.UserAgent, &x.MaxStreams, &x.Position, &x.Enabled); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// ExtraSource returns an additional source (nil if unknown).
func (s *Store) ExtraSource(ctx context.Context, id int64) (*ExtraSource, error) {
	var x ExtraSource
	err := s.db.QueryRowContext(ctx, `SELECT id, kind, name, url, username, password, user_agent, max_streams, position, enabled
		FROM sources_extra WHERE id = ?`, id).Scan(&x.ID, &x.Kind, &x.Name, &x.URL, &x.Username, &x.Password, &x.UserAgent, &x.MaxStreams, &x.Position, &x.Enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &x, err
}

// SaveExtraSource creates (ID 0: next number, at least 2) or updates an additional source; returns its number.
func (s *Store) SaveExtraSource(ctx context.Context, x ExtraSource) (int64, error) {
	if x.ID == 0 {
		var next int64
		if err := s.db.QueryRowContext(ctx, `SELECT max(coalesce(max(id), 1), 1) + 1 FROM sources_extra`).Scan(&next); err != nil {
			return 0, err
		}
		_, err := s.db.ExecContext(ctx, `INSERT INTO sources_extra (id, kind, name, url, username, password, user_agent, max_streams, position, enabled, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, next, x.Kind, x.Name, x.URL, x.Username, x.Password, x.UserAgent, x.MaxStreams, x.Position, x.Enabled, time.Now().Unix())
		return next, err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE sources_extra SET kind = ?, name = ?, url = ?, username = ?, password = ?, user_agent = ?,
		max_streams = ?, position = ?, enabled = ? WHERE id = ?`, x.Kind, x.Name, x.URL, x.Username, x.Password, x.UserAgent, x.MaxStreams, x.Position, x.Enabled, x.ID)
	return x.ID, err
}

// DeleteExtraSource removes an additional source and everything that comes from it: publications, titles that have
// no other, channels.
func (s *Store) DeleteExtraSource(ctx context.Context, id int64) error {
	if id <= 1 {
		return ErrInvalid
	}
	lo, hi := KeyRange(id)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM streams WHERE stream_key BETWEEN ? AND ?`,
		`DELETE FROM channels WHERE stream_key BETWEEN ? AND ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, lo, hi); err != nil {
			return err
		}
	}
	// Titles without any publication left.
	if _, err := tx.ExecContext(ctx, `DELETE FROM titles WHERE NOT EXISTS (SELECT 1 FROM streams WHERE streams.title_id = titles.id)
		AND EXISTS (SELECT 1 FROM streams)`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sources_extra WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// StaleStreams counts, for a source (key bounds lo-hi), its publications of a type and those a purge
// would delete (missing since before).
func (s *Store) StaleStreams(ctx context.Context, kind string, lo, hi int64, before time.Time) (total, stale int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(seen_at < ?), 0) FROM streams
WHERE kind = ? AND stream_key BETWEEN ? AND ?`, before.Unix(), kind, lo, hi).Scan(&total, &stale)
	return total, stale, err
}

// PurgeSourceStreams removes a source's publications missing since before, then the titles that have no
// publication left (all sources combined). Their positions and My List are set aside: the title may come back.
func (s *Store) PurgeSourceStreams(ctx context.Context, kind string, lo, hi int64, before time.Time) (titles int64, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM streams WHERE kind = ? AND stream_key BETWEEN ? AND ? AND seen_at < ?`,
		kind, lo, hi, before.Unix()); err != nil {
		return 0, err
	}
	if err := pendUserData(ctx, tx, 0, orphanTitles, kind); err != nil {
		return 0, err
	}
	r, err := tx.ExecContext(ctx, `DELETE FROM titles AS t WHERE `+orphanTitles, kind)
	if err != nil {
		return 0, err
	}
	n, _ := r.RowsAffected()
	return n, tx.Commit()
}

// StaleSourceChannels counts a source's channels and those missing since before.
func (s *Store) StaleSourceChannels(ctx context.Context, lo, hi int64, before time.Time) (total, stale int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(seen_at < ?), 0) FROM channels WHERE stream_key BETWEEN ? AND ?`,
		before.Unix(), lo, hi).Scan(&total, &stale)
	return total, stale, err
}

// PurgeSourceChannels removes a source's channels missing since before.
func (s *Store) PurgeSourceChannels(ctx context.Context, lo, hi int64, before time.Time) (int64, error) {
	r, err := s.db.ExecContext(ctx, `DELETE FROM channels WHERE stream_key BETWEEN ? AND ? AND seen_at < ?`, lo, hi, before.Unix())
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// SourceCounts counts the titles (having at least one publication from this source) and the channels of a source.
func (s *Store) SourceCounts(ctx context.Context, lo, hi int64) (titles, channels int, err error) {
	if err = s.db.QueryRowContext(ctx, `SELECT count(DISTINCT title_id) FROM streams WHERE stream_key BETWEEN ? AND ?`, lo, hi).Scan(&titles); err != nil {
		return
	}
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM channels WHERE stream_key BETWEEN ? AND ?`, lo, hi).Scan(&channels)
	return
}
