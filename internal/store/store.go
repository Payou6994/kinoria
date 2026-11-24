package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Title struct {
	ID          int64   `json:"id"`
	Kind        string  `json:"kind"`
	SourceID    int64   `json:"-"`
	UUID        string  `json:"uuid"`
	Name        string  `json:"name"`
	Year        int     `json:"year,omitempty"`
	Description string  `json:"description,omitempty"`
	Genres      string  `json:"genres,omitempty"`
	Rating      float64 `json:"rating,omitempty"`
	Poster      string  `json:"poster,omitempty"`
	TMDBID      string  `json:"tmdbId,omitempty"`
}

type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS titles (
	id          INTEGER PRIMARY KEY,
	kind        TEXT    NOT NULL CHECK (kind IN ('movie','series')),
	source_id   INTEGER NOT NULL,
	uuid        TEXT    NOT NULL DEFAULT '',
	name        TEXT    NOT NULL,
	year        INTEGER NOT NULL DEFAULT 0,
	description TEXT    NOT NULL DEFAULT '',
	genres      TEXT    NOT NULL DEFAULT '',
	rating      REAL    NOT NULL DEFAULT 0,
	poster      TEXT    NOT NULL DEFAULT '',
	tmdb_id     TEXT    NOT NULL DEFAULT '',
	added_at    INTEGER NOT NULL,
	seen_at     INTEGER NOT NULL,
	UNIQUE (kind, source_id)
);
CREATE INDEX IF NOT EXISTS titles_kind_added ON titles (kind, added_at DESC);

CREATE TABLE IF NOT EXISTS profiles (
	id         INTEGER PRIMARY KEY,
	name       TEXT    NOT NULL UNIQUE,
	created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS progress (
	profile_id  INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
	title_id    INTEGER NOT NULL REFERENCES titles(id) ON DELETE CASCADE,
	episode_key TEXT    NOT NULL DEFAULT '',
	position_s  INTEGER NOT NULL,
	duration_s  INTEGER NOT NULL,
	updated_at  INTEGER NOT NULL,
	PRIMARY KEY (profile_id, title_id, episode_key)
);
`

func Open(path string) (*Store, error) {
	q := url.Values{}
	for _, p := range []string{"journal_mode(WAL)", "busy_timeout(5000)", "foreign_keys(1)", "synchronous(NORMAL)"} {
		q.Add("_pragma", p)
	}
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("schema: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// Upsert enregistre un lot de titres et marque leur présence (seen_at) pour la purge de fin de sync.
func (s *Store) Upsert(ctx context.Context, titles []Title, seen time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := tx.PrepareContext(ctx, `
INSERT INTO titles (kind, source_id, uuid, name, year, description, genres, rating, poster, tmdb_id, added_at, seen_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (kind, source_id) DO UPDATE SET
	uuid = excluded.uuid, name = excluded.name, year = excluded.year, description = excluded.description,
	genres = excluded.genres, rating = excluded.rating, poster = excluded.poster, tmdb_id = excluded.tmdb_id,
	seen_at = excluded.seen_at`)
	if err != nil {
		return err
	}
	defer st.Close()
	ts := seen.Unix()
	for _, t := range titles {
		if _, err := st.ExecContext(ctx, t.Kind, t.SourceID, t.UUID, t.Name, t.Year, t.Description, t.Genres, t.Rating, t.Poster, t.TMDBID, ts, ts); err != nil {
			return fmt.Errorf("upsert %s %d: %w", t.Kind, t.SourceID, err)
		}
	}
	return tx.Commit()
}

// Purge supprime les titres d'un type absents de la dernière sync complète.
func (s *Store) Purge(ctx context.Context, kind string, before time.Time) (int64, error) {
	r, err := s.db.ExecContext(ctx, `DELETE FROM titles WHERE kind = ? AND seen_at < ?`, kind, before.Unix())
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

const cols = `id, kind, source_id, uuid, name, year, description, genres, rating, poster, tmdb_id`

func (s *Store) query(ctx context.Context, q string, args ...any) ([]Title, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Title{}
	for rows.Next() {
		var t Title
		if err := rows.Scan(&t.ID, &t.Kind, &t.SourceID, &t.UUID, &t.Name, &t.Year, &t.Description, &t.Genres, &t.Rating, &t.Poster, &t.TMDBID); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) Get(ctx context.Context, id int64) (*Title, error) {
	ts, err := s.query(ctx, `SELECT `+cols+` FROM titles WHERE id = ?`, id)
	if err != nil || len(ts) == 0 {
		return nil, err
	}
	return &ts[0], nil
}

func (s *Store) Latest(ctx context.Context, kind string, limit int) ([]Title, error) {
	return s.query(ctx, `SELECT `+cols+` FROM titles WHERE kind = ? AND poster <> '' ORDER BY added_at DESC, id DESC LIMIT ?`, kind, limit)
}

func (s *Store) ByGenre(ctx context.Context, kind, genre string, limit int) ([]Title, error) {
	return s.query(ctx, `SELECT `+cols+` FROM titles WHERE kind = ? AND poster <> '' AND (',' || genres || ',') LIKE ? ORDER BY rating DESC, year DESC LIMIT ?`,
		kind, "%,"+genre+",%", limit)
}

func (s *Store) Featured(ctx context.Context) (*Title, error) {
	ts, err := s.query(ctx, `SELECT `+cols+` FROM titles WHERE poster <> '' AND description <> '' AND rating >= 7 ORDER BY random() LIMIT 1`)
	if err != nil || len(ts) == 0 {
		return nil, err
	}
	return &ts[0], nil
}

func (s *Store) Search(ctx context.Context, q string, limit int) ([]Title, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return []Title{}, nil
	}
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
	return s.query(ctx, `SELECT `+cols+` FROM titles WHERE name LIKE ? ESCAPE '\' ORDER BY (name LIKE ? ESCAPE '\') DESC, rating DESC LIMIT ?`,
		"%"+esc+"%", esc+"%", limit)
}

type GenreCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func (s *Store) TopGenres(ctx context.Context, kind string, n int) ([]GenreCount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT genres FROM titles WHERE kind = ? AND genres <> ''`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			return nil, err
		}
		for _, x := range strings.Split(g, ",") {
			if x = strings.TrimSpace(x); x != "" {
				counts[x]++
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]GenreCount, 0, len(counts))
	for k, v := range counts {
		out = append(out, GenreCount{k, v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	if len(out) > n {
		out = out[:n]
	}
	return out, nil
}

func (s *Store) Counts(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT kind, count(*) FROM titles GROUP BY kind`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{"movie": 0, "series": 0}
	for rows.Next() {
		var k string
		var c int
		if err := rows.Scan(&k, &c); err != nil {
			return nil, err
		}
		out[k] = c
	}
	return out, rows.Err()
}
