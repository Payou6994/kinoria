package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Avec une source Xtream, le fournisseur publie souvent le même film plusieurs fois (catégories « 4K », « VOSTFR »,
// de genre…). Kinoria regroupe ces publications en un seul titre (clé d'identité titles.ident) et garde chacune dans
// streams : ce sont les versions proposées à la lecture. Ma liste et la progression ne pointent que vers titles.id.

const streamsSchema = `CREATE TABLE IF NOT EXISTS streams (
	kind        TEXT    NOT NULL,             -- movie | series
	stream_key  INTEGER NOT NULL,             -- stream_id (film) ou series_id (série) chez la source
	title_id    INTEGER NOT NULL REFERENCES titles(id) ON DELETE CASCADE,
	name        TEXT    NOT NULL DEFAULT '',  -- nom brut chez le fournisseur
	category    TEXT    NOT NULL DEFAULT '',  -- nom de la catégorie du fournisseur
	container   TEXT    NOT NULL DEFAULT '',
	tags        TEXT    NOT NULL DEFAULT '',  -- étiquettes retirées du nom (4K, VOSTFR…), séparées par des virgules
	added_at    INTEGER NOT NULL DEFAULT 0,
	modified_at INTEGER NOT NULL DEFAULT 0,   -- séries : last_modified (relire les épisodes s'il change)
	tech        TEXT    NOT NULL DEFAULT '',  -- fiche technique en cache (JSON)
	seen_at     INTEGER NOT NULL,
	PRIMARY KEY (kind, stream_key)
)`

// Stream est une publication d'un titre chez la source.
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

// Group est un titre et ses publications, tel que la synchro l'a regroupé.
type Group struct {
	Title   Title // Ident obligatoire ; SourceID = plus petite clé de flux (stable d'une synchro à l'autre)
	Streams []Stream
}

// UpsertGroups enregistre des titres regroupés par clé d'identité et leurs flux, et marque leur présence (seen_at).
func (s *Store) UpsertGroups(ctx context.Context, groups []Group, seen time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// La clé source_id d'un titre peut passer à un autre titre quand les regroupements changent : on la libère d'abord.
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
		var id int64
		if err := title.QueryRowContext(ctx, t.Kind, t.SourceID, t.Ident, t.Name, t.Year, t.Description, t.Genres, t.Rating,
			t.Poster, t.TMDBID, t.Duration, added, ts, searchFold(t.Name)).Scan(&id); err != nil {
			return fmt.Errorf("titre %s %q : %w", t.Kind, t.Ident, err)
		}
		for _, st := range g.Streams {
			if _, err := stream.ExecContext(ctx, t.Kind, st.Key, id, st.Name, st.Category, st.Container, st.Tags,
				st.AddedAt, st.ModifiedAt, ts); err != nil {
				return fmt.Errorf("flux %s %d : %w", t.Kind, st.Key, err)
			}
		}
	}
	return tx.Commit()
}

// PurgeStreams supprime les flux d'un type absents de la dernière synchro complète.
func (s *Store) PurgeStreams(ctx context.Context, kind string, before time.Time) (int64, error) {
	r, err := s.db.ExecContext(ctx, `DELETE FROM streams WHERE kind = ? AND seen_at < ?`, kind, before.Unix())
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// StaleCount compte les titres d'un type et ceux qu'une purge supprimerait (absents depuis before).
func (s *Store) StaleCount(ctx context.Context, kind string, before time.Time) (total, stale int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(seen_at < ?), 0) FROM titles WHERE kind = ?`,
		before.Unix(), kind).Scan(&total, &stale)
	return total, stale, err
}

// Streams renvoie les publications d'un titre, de la plus petite clé à la plus grande.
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

// StreamEpisodes renvoie les épisodes en cache (JSON) d'une publication de série et leur date d'enregistrement.
func (s *Store) StreamEpisodes(ctx context.Context, key int64) (string, time.Time, error) {
	var v string
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT episodes, episodes_at FROM streams WHERE kind = 'series' AND stream_key = ?`, key).Scan(&v, &at)
	if err != nil || at == 0 {
		return v, time.Time{}, err
	}
	return v, time.Unix(at, 0), nil
}

// SetStreamEpisodes met en cache les épisodes (JSON) d'une publication de série.
func (s *Store) SetStreamEpisodes(ctx context.Context, key int64, episodes string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE streams SET episodes = ?, episodes_at = ? WHERE kind = 'series' AND stream_key = ?`, episodes, at.Unix(), key)
	return err
}

// StreamTech renvoie le titre d'une publication et sa fiche technique en cache (JSON, vide si inconnue).
// ok est faux si la publication est inconnue.
func (s *Store) StreamTech(ctx context.Context, kind string, key int64) (titleID int64, tech string, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT title_id, tech FROM streams WHERE kind = ? AND stream_key = ?`, kind, key).Scan(&titleID, &tech)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, nil
	}
	return titleID, tech, err == nil, err
}

// SetStreamTech met en cache la fiche technique d'un flux.
func (s *Store) SetStreamTech(ctx context.Context, kind string, key int64, tech string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE streams SET tech = ? WHERE kind = ? AND stream_key = ?`, tech, kind, key)
	return err
}

// CategoryCounts compte, par catégorie du fournisseur, les titres importés d'un type (une catégorie exclue vaut 0).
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

// DropStreams retire des publications écartées volontairement (catégories ou genres exclus par l'administrateur), puis
// les titres regroupés qui n'ont plus aucune publication. Contrairement à la purge de fin de synchro, ces suppressions
// sont voulues : elles ne passent pas par le garde-fou contre les disparitions massives. Renvoie le nombre de titres retirés.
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
	r, err := tx.ExecContext(ctx, `DELETE FROM titles WHERE kind = ? AND ident <> ''
		AND NOT EXISTS (SELECT 1 FROM streams WHERE streams.title_id = titles.id)`, kind)
	if err != nil {
		return 0, err
	}
	n, _ := r.RowsAffected()
	return n, tx.Commit()
}
