package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"
)

// With an Xtream source, the provider often publishes the same movie several times ("4K", "VOSTFR",
// genre categories…). Kinoria groups these publications into a single title (identity key titles.ident) and keeps each one in
// streams: these are the versions offered for playback. My List and progress only point to titles.id.

const streamsSchema = `CREATE TABLE IF NOT EXISTS streams (
	kind        TEXT    NOT NULL,             -- movie | series
	stream_key  INTEGER NOT NULL,             -- stream_id (movie) or series_id (series) at the source
	title_id    INTEGER NOT NULL REFERENCES titles(id) ON DELETE CASCADE,
	name        TEXT    NOT NULL DEFAULT '',  -- raw name at the provider
	category    TEXT    NOT NULL DEFAULT '',  -- provider category name
	container   TEXT    NOT NULL DEFAULT '',
	tags        TEXT    NOT NULL DEFAULT '',  -- labels removed from the name (4K, VOSTFR…), comma-separated
	added_at    INTEGER NOT NULL DEFAULT 0,
	modified_at INTEGER NOT NULL DEFAULT 0,   -- series: last_modified (reread the episodes if it changes)
	tech        TEXT    NOT NULL DEFAULT '',  -- cached technical sheet (JSON)
	seen_at     INTEGER NOT NULL,
	PRIMARY KEY (kind, stream_key)
)`

// Stream is a publication of a title at the source.
type Stream struct {
	Kind       string `json:"-"`
	Key        int64  `json:"key"`
	TitleID    int64  `json:"-"`
	Name       string `json:"name,omitempty"`
	Category   string `json:"category,omitempty"`
	Container  string `json:"container"`
	Tags       string `json:"tags,omitempty"`
	AddedAt    int64  `json:"-"`
	ModifiedAt int64  `json:"-"`
	Tech       string `json:"-"`
}

// Group is a title and its publications, as grouped by the sync.
type Group struct {
	Title   Title // Ident required; SourceID = smallest stream key (stable from one sync to the next)
	Streams []Stream
}

// UpsertGroups saves titles grouped by identity key and their streams, and marks their presence (seen_at).
func (s *Store) UpsertGroups(ctx context.Context, groups []Group, seen time.Time) error {
	// Stored titles, read once before writing: an unchanged one is not rewritten (every title was
	// rewritten at every sync, its large columns, episodes, sources and details, with it). Presence is tracked by the
	// streams.
	stored := map[string]Title{}
	byID := map[int64]Title{}
	if len(groups) > 0 {
		rows, err := s.db.QueryContext(ctx, `SELECT id, ident, source_id, name, year, description, genres, rating, poster, duration, tmdb_id
FROM titles WHERE kind = ? AND ident <> ''`, groups[0].Title.Kind)
		if err != nil {
			return err
		}
		for rows.Next() {
			var t Title
			if err := rows.Scan(&t.ID, &t.Ident, &t.SourceID, &t.Name, &t.Year, &t.Description, &t.Genres, &t.Rating, &t.Poster,
				&t.Duration, &t.TMDBID); err != nil {
				rows.Close()
				return err
			}
			stored[t.Ident], byID[t.ID] = t, t
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A title's source_id key can move to another title when groupings change: it is freed first.
	free, err := tx.PrepareContext(ctx, `UPDATE titles SET source_id = -id WHERE kind = ? AND source_id = ? AND ident <> ?`)
	if err != nil {
		return err
	}
	defer free.Close()
	title, err := tx.PrepareContext(ctx, `
INSERT INTO titles (kind, source_id, ident, uuid, name, year, description, genres, rating, poster, tmdb_id, duration, added_at, seen_at, search_name)
VALUES (?, ?, ?, '', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (kind, ident) WHERE ident <> '' DO UPDATE SET
	source_id = excluded.source_id, name = excluded.name, search_name = excluded.search_name,
	year        = CASE WHEN excluded.year > 0 THEN excluded.year ELSE titles.year END,
	description = CASE WHEN excluded.description <> '' THEN excluded.description ELSE titles.description END,
	genres      = CASE WHEN excluded.genres <> '' THEN excluded.genres ELSE titles.genres END,
	rating      = CASE WHEN excluded.rating > 0 THEN excluded.rating ELSE titles.rating END,
	poster      = CASE WHEN excluded.poster <> '' THEN excluded.poster ELSE titles.poster END,
	enriched_at = CASE WHEN excluded.tmdb_id <> titles.tmdb_id THEN 0 ELSE titles.enriched_at END,
	duration    = CASE WHEN excluded.duration > 0 THEN excluded.duration ELSE titles.duration END,
	tmdb_id = excluded.tmdb_id, seen_at = excluded.seen_at
RETURNING id`)
	if err != nil {
		return err
	}
	defer title.Close()
	stream, err := tx.PrepareContext(ctx, `
INSERT INTO streams (kind, stream_key, title_id, name, category, container, tags, added_at, modified_at, seen_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (kind, stream_key) DO UPDATE SET
	title_id = excluded.title_id, name = excluded.name, category = excluded.category, container = excluded.container,
	tags = excluded.tags, added_at = excluded.added_at, seen_at = excluded.seen_at,
	tech = CASE WHEN excluded.modified_at <> streams.modified_at THEN '' ELSE streams.tech END,
	modified_at = excluded.modified_at`)
	if err != nil {
		return err
	}
	defer stream.Close()
	owner, err := tx.PrepareContext(ctx, `SELECT title_id FROM streams WHERE kind = ? AND stream_key = ?`)
	if err != nil {
		return err
	}
	defer owner.Close()
	ts := seen.Unix()
	for _, g := range groups {
		t := g.Title
		if t.Ident == "" {
			return fmt.Errorf("titre %q sans clé d'identité", t.Name)
		}
		if _, err := free.ExecContext(ctx, t.Kind, t.SourceID, t.Ident); err != nil {
			return err
		}
		added := t.AddedAt
		if added == 0 {
			added = ts
		}
		// The same work stored under another identity until now (the provider added its TMDb ID, its year…): the titles
		// its publications belonged to.
		var former []int64
		for _, st := range g.Streams {
			var id int64
			err := owner.QueryRowContext(ctx, t.Kind, st.Key).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if o, ok := byID[id]; ok && o.Ident != t.Ident && !slices.Contains(former, id) && sameWork(o, t) {
				former = append(former, id)
			}
		}
		old, known := stored[t.Ident]
		known = known && t.Kind == groups[0].Title.Kind // stored titles were read for the first group's type
		if !known {
			// It takes its new identity in place, with everything attached to it.
			for i, id := range former {
				left, err := streamsLeft(ctx, tx, id, g.Streams)
				if err != nil {
					return err
				}
				if left {
					continue // still published under its former identity
				}
				if _, err := tx.ExecContext(ctx, `UPDATE titles SET ident = ? WHERE id = ?`, t.Ident, id); err != nil {
					return err
				}
				old, known = byID[id], true
				delete(stored, old.Ident)
				old.Ident = t.Ident
				stored[t.Ident], byID[id] = old, old
				former = slices.Delete(former, i, i+1)
				break
			}
		}
		id := old.ID
		if !known || titleChanged(old, t) {
			if err := title.QueryRowContext(ctx, t.Kind, t.SourceID, t.Ident, t.Name, t.Year, t.Description, t.Genres, t.Rating,
				t.Poster, t.TMDBID, t.Duration, added, ts, searchFold(t.Name)).Scan(&id); err != nil {
				return fmt.Errorf("titre %s %q : %w", t.Kind, t.Ident, err)
			}
		}
		for _, st := range g.Streams {
			if _, err := stream.ExecContext(ctx, t.Kind, st.Key, id, st.Name, st.Category, st.Container, st.Tags,
				st.AddedAt, st.ModifiedAt, ts); err != nil {
				return fmt.Errorf("flux %s %d : %w", t.Kind, st.Key, err)
			}
		}
		for _, from := range former {
			left, err := streamsLeft(ctx, tx, from, nil)
			if err != nil {
				return err
			}
			if !left {
				if err := moveUserData(ctx, tx, from, id); err != nil {
					return err
				}
			}
		}
	}
	return tx.Commit()
}

// sameWork tells whether a stored title and one from the source, sharing a publication, are the same work: same TMDb
// ID, or same name without contradictory years. A provider can also give a number to another film.
func sameWork(old, t Title) bool {
	if old.TMDBID != "" && old.TMDBID == t.TMDBID {
		return true
	}
	if fold(old.Name) != fold(t.Name) {
		return false
	}
	return old.Year == 0 || t.Year == 0 || max(old.Year, t.Year)-min(old.Year, t.Year) <= 1
}

// streamsLeft tells whether a title has publications other than these.
func streamsLeft(ctx context.Context, tx *sql.Tx, title int64, but []Stream) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT stream_key FROM streams WHERE title_id = ?`, title)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var key int64
		if err := rows.Scan(&key); err != nil {
			return false, err
		}
		if !slices.ContainsFunc(but, func(s Stream) bool { return s.Key == key }) {
			return true, nil
		}
	}
	return false, rows.Err()
}

// titleChanged tells whether the sync brings something new to a stored title, with the upsert's own rules (empty
// or zero values from the source keep the stored ones).
func titleChanged(old, t Title) bool {
	return old.SourceID != t.SourceID || old.Name != t.Name || old.TMDBID != t.TMDBID ||
		(t.Year > 0 && old.Year != t.Year) || (t.Description != "" && old.Description != t.Description) ||
		(t.Genres != "" && old.Genres != t.Genres) || (t.Rating > 0 && old.Rating != t.Rating) ||
		(t.Poster != "" && old.Poster != t.Poster) || (t.Duration > 0 && old.Duration != t.Duration)
}

// PurgeStreams deletes the streams of a type missing from the last full sync.
func (s *Store) PurgeStreams(ctx context.Context, kind string, before time.Time) (int64, error) {
	r, err := s.db.ExecContext(ctx, `DELETE FROM streams WHERE kind = ? AND seen_at < ?`, kind, before.Unix())
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// StaleCount counts the titles of a type and those a purge would delete (missing since before).
func (s *Store) StaleCount(ctx context.Context, kind string, before time.Time) (total, stale int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(seen_at < ?), 0) FROM titles WHERE kind = ?`,
		before.Unix(), kind).Scan(&total, &stale)
	return total, stale, err
}

// Streams returns a title's publications, from the smallest key to the largest.
func (s *Store) Streams(ctx context.Context, titleID int64) ([]Stream, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT kind, stream_key, title_id, name, category, container, tags, added_at, modified_at, tech
FROM streams WHERE title_id = ? ORDER BY stream_key`, titleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Stream
	for rows.Next() {
		var st Stream
		if err := rows.Scan(&st.Kind, &st.Key, &st.TitleID, &st.Name, &st.Category, &st.Container, &st.Tags,
			&st.AddedAt, &st.ModifiedAt, &st.Tech); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// StreamEpisodes returns the cached episodes (JSON) of a series publication and their save date.
func (s *Store) StreamEpisodes(ctx context.Context, key int64) (string, time.Time, error) {
	var v string
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT episodes, episodes_at FROM streams WHERE kind = 'series' AND stream_key = ?`, key).Scan(&v, &at)
	if err != nil || at == 0 {
		return v, time.Time{}, err
	}
	return v, time.Unix(at, 0), nil
}

// SetStreamEpisodes caches the episodes (JSON) of a series publication.
func (s *Store) SetStreamEpisodes(ctx context.Context, key int64, episodes string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE streams SET episodes = ?, episodes_at = ? WHERE kind = 'series' AND stream_key = ?`, episodes, at.Unix(), key)
	return err
}

// StreamTech returns a publication's title and its cached technical sheet (JSON, empty if unknown).
// ok is false if the publication is unknown.
func (s *Store) StreamTech(ctx context.Context, kind string, key int64) (titleID int64, tech string, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT title_id, tech FROM streams WHERE kind = ? AND stream_key = ?`, kind, key).Scan(&titleID, &tech)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, nil
	}
	return titleID, tech, err == nil, err
}

// SetStreamTech caches a stream's technical sheet.
func (s *Store) SetStreamTech(ctx context.Context, kind string, key int64, tech string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE streams SET tech = ? WHERE kind = ? AND stream_key = ?`, tech, kind, key)
	return err
}

// CategoryCounts counts, per provider category, the imported titles of a type (an excluded category counts 0).
func (s *Store) CategoryCounts(ctx context.Context, kind string) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT category, count(DISTINCT title_id) FROM streams WHERE kind = ? GROUP BY category`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var c string
		var n int
		if err := rows.Scan(&c, &n); err != nil {
			return nil, err
		}
		out[c] = n
	}
	return out, rows.Err()
}

// DropStreams removes publications deliberately filtered out (categories or genres excluded by the administrator), then
// the grouped titles that have no publication left. Unlike the end-of-sync purge, these deletions
// are intentional: they bypass the safeguard against mass disappearances. Returns the number of titles removed.
func (s *Store) DropStreams(ctx context.Context, kind string, keys []int64) (int64, error) {
	if len(keys) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	del, err := tx.PrepareContext(ctx, `DELETE FROM streams WHERE kind = ? AND stream_key = ?`)
	if err != nil {
		return 0, err
	}
	defer del.Close()
	for _, k := range keys {
		if _, err := del.ExecContext(ctx, kind, k); err != nil {
			return 0, err
		}
	}
	const gone = orphanTitles + ` AND t.ident <> ''`
	if err := pendUserData(ctx, tx, 0, gone, kind); err != nil { // the category may be shown again
		return 0, err
	}
	r, err := tx.ExecContext(ctx, `DELETE FROM titles AS t WHERE `+gone, kind)
	if err != nil {
		return 0, err
	}
	n, _ := r.RowsAffected()
	return n, tx.Commit()
}
