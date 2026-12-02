package store

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// Program guide: the programs of the imported channels over a short window (a few hours past, a day
// and a half ahead), replaced as a whole at each import. epg_id is the channel's key (GuideKey).

const guideSchema = `CREATE TABLE IF NOT EXISTS programmes (
	epg_id      TEXT    NOT NULL,
	start       INTEGER NOT NULL,
	stop        INTEGER NOT NULL,
	title       TEXT    NOT NULL,
	description TEXT    NOT NULL DEFAULT '',
	category    TEXT    NOT NULL DEFAULT ''
)`

const guideAtKey = "guide_at"

// Programme is a stored program.
type Programme struct {
	EPGID       string    `json:"-"`
	Start       time.Time `json:"start"`
	Stop        time.Time `json:"stop"`
	Title       string    `json:"title"`
	Description string    `json:"description,omitempty"`
	Category    string    `json:"category,omitempty"`
}

// GuideKey is the key under which a channel's programs are stored: its guide ID in lowercase,
// or "ch:<id>" when the channel has none (programs found by its name in an external guide).
func GuideKey(c Channel) string {
	if c.EPGID != "" {
		return strings.ToLower(c.EPGID)
	}
	return "ch:" + strconv.FormatInt(c.Key, 10)
}

// ReplaceGuide replaces the whole guide with these programs and records the import date.
func (s *Store) ReplaceGuide(ctx context.Context, progs []Programme, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM programmes`); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO programmes (epg_id, start, stop, title, description, category) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, p := range progs {
		if _, err := stmt.ExecContext(ctx, strings.ToLower(p.EPGID), p.Start.Unix(), p.Stop.Unix(), p.Title, p.Description, p.Category); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		guideAtKey, strconv.FormatInt(at.Unix(), 10)); err != nil {
		return err
	}
	return tx.Commit()
}

// SetGuideAt records a guide import without touching the programs (guide received empty: the old one is kept,
// without rereading it at each sync).
func (s *Store) SetGuideAt(ctx context.Context, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		guideAtKey, strconv.FormatInt(at.Unix(), 10))
	return err
}

// ChannelNowNext returns the current and next program of a single channel, with their descriptions.
func (s *Store) ChannelNowNext(ctx context.Context, key string, at time.Time) ([]Programme, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT epg_id, start, stop, title, description, category FROM programmes
		WHERE epg_id = ? AND stop > ? ORDER BY start LIMIT 2`, key, at.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Programme
	for rows.Next() {
		var p Programme
		var start, stop int64
		if err := rows.Scan(&p.EPGID, &start, &stop, &p.Title, &p.Description, &p.Category); err != nil {
			return nil, err
		}
		p.Start, p.Stop = time.Unix(start, 0), time.Unix(stop, 0)
		out = append(out, p)
	}
	return out, rows.Err()
}

// GuideAt returns the date of the last guide import (zero if there never was one).
func (s *Store) GuideAt(ctx context.Context) time.Time {
	var v string
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, guideAtKey).Scan(&v); err != nil {
		return time.Time{}
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	return time.Unix(n, 0)
}

// NowNext returns, for each guide ID, the program airing at at and the next one (at most two, in
// order), without their descriptions (channel list: light response). Only programs in the next 6 h are read.
func (s *Store) NowNext(ctx context.Context, at time.Time) (map[string][]Programme, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT epg_id, start, stop, title, '', category FROM (
		SELECT epg_id, start, stop, title, category, row_number() OVER (PARTITION BY epg_id ORDER BY start) AS n
		FROM programmes WHERE stop > ? AND start < ?
	) WHERE n <= 2 ORDER BY epg_id, start`, at.Unix(), at.Add(6*time.Hour).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Programme{}
	for rows.Next() {
		var p Programme
		var start, stop int64
		if err := rows.Scan(&p.EPGID, &start, &stop, &p.Title, &p.Description, &p.Category); err != nil {
			return nil, err
		}
		p.Start, p.Stop = time.Unix(start, 0), time.Unix(stop, 0)
		out[p.EPGID] = append(out[p.EPGID], p)
	}
	return out, rows.Err()
}

// Schedule returns the programs of the given guide keys that overlap [from, to), per key and in order.
func (s *Store) Schedule(ctx context.Context, keys []string, from, to time.Time) (map[string][]Programme, error) {
	out := map[string][]Programme{}
	if len(keys) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(keys)+2)
	marks := make([]string, len(keys))
	for i, k := range keys {
		marks[i] = "?"
		args = append(args, k)
	}
	args = append(args, to.Unix(), from.Unix())
	// Only "?" are added to the query; the values are passed as parameters.
	query := `SELECT epg_id, start, stop, title, description, category FROM programmes
		WHERE epg_id IN (` + strings.Join(marks, ",") + `) AND start < ? AND stop > ? ORDER BY epg_id, start` // #nosec G202 -- "?" placeholders only
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p Programme
		var start, stop int64
		if err := rows.Scan(&p.EPGID, &start, &stop, &p.Title, &p.Description, &p.Category); err != nil {
			return nil, err
		}
		p.Start, p.Stop = time.Unix(start, 0), time.Unix(stop, 0)
		out[p.EPGID] = append(out[p.EPGID], p)
	}
	return out, rows.Err()
}
