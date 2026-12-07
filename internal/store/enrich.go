package store

import (
	"context"
	"time"
)

type EnrichTarget struct {
	ID     int64
	Kind   string
	TMDBID string
}

// PendingEnrich lists the titles with a TMDb id not yet enriched, those seen first: TMDb trending
// (Top 10, featured), then the most recently added (New), then the rest.
func (s *Store) PendingEnrich(ctx context.Context, limit int) ([]EnrichTarget, error) {
	// A title left without an overview is retried after 7 days (TMDb fills in over time, especially for recent releases).
	retry := time.Now().Add(-7 * 24 * time.Hour).Unix()
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, tmdb_id FROM titles WHERE tmdb_id <> ''
AND (enriched_at = 0 OR (description = '' AND enriched_at < ?) OR (kind = 'movie' AND collection_id < 0))
ORDER BY EXISTS (SELECT 1 FROM trending WHERE tr_kind = titles.kind AND tr_tmdb = titles.tmdb_id) DESC, added_at DESC, id DESC
LIMIT ?`, retry, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EnrichTarget
	for rows.Next() {
		var t EnrichTarget
		if err := rows.Scan(&t.ID, &t.Kind, &t.TMDBID); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

type Enrichment struct {
	Description string
	Genres      string
	Rating      float64
	Poster      string
	Backdrop    string
	Logo        string
	Cast        []string
	Directors   []string
	Trailer     string
	Popularity  float64
	Votes       int    // number of TMDb votes behind the rating
	Lang        string // original language (ISO 639-1: fr, en, ja…)
	Runtime     int    // runtime in minutes (movies), 0 if unknown
	CertAge     int    // minimum age of the rating (-1: none), kids profiles
	// Collection (saga) the movie belongs to at TMDb (ticket #235): 0 and "" when none.
	CollectionID int64
	Collection   string
	// People: cast and directors with their TMDb IDs (Latin names, ticket #23); not stored.
	People []Person
}

// Person: a person at TMDb.
type Person struct {
	ID   int64
	Name string
}

// EnrichCounts returns the number of titles with a TMDb id and the number left to enrich.
func (s *Store) EnrichCounts(ctx context.Context) (total, pending int, err error) {
	retry := time.Now().Add(-7 * 24 * time.Hour).Unix()
	err = s.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(enriched_at = 0 OR (description = '' AND enriched_at < ?) OR (kind = 'movie' AND collection_id < 0)), 0)
FROM titles WHERE tmdb_id <> ''`, retry).Scan(&total, &pending)
	return total, pending, err
}

// SetEnriched applies the TMDb metadata; an empty descriptive field keeps the existing value.
func (s *Store) SetEnriched(ctx context.Context, id int64, e *Enrichment) error {
	now := time.Now().Unix()
	if e == nil {
		_, err := s.db.ExecContext(ctx, `UPDATE titles SET enriched_at = ?, collection_id = 0 WHERE id = ?`, now, id)
		return err
	}
	_, err := s.db.ExecContext(ctx, `
UPDATE titles SET
	description = CASE WHEN ? <> '' THEN ? ELSE description END,
	genres      = CASE WHEN ? <> '' THEN ? ELSE genres END,
	rating      = CASE WHEN ? >= 20 OR rating = 0 THEN ? ELSE rating END,
	votes = ?, tmdb_rating = ?,
	poster      = CASE WHEN poster = '' THEN ? ELSE poster END,
	backdrop    = CASE WHEN ? <> '' THEN ? ELSE backdrop END,
	logo = ?, cast_names = ?, directors = ?, trailer = ?, popularity = ?, tmdb_poster = ?,
	orig_lang   = CASE WHEN ? <> '' THEN ? ELSE orig_lang END,
	runtime     = CASE WHEN ? > 0 THEN ? ELSE runtime END,
	cert_age = ?, cert_at = ?,
	collection_id = ?, collection = ?,
	enriched_at = ?
WHERE id = ?`,
		e.Description, e.Description, e.Genres, e.Genres, e.Votes, e.Rating, e.Votes, e.Rating, e.Poster, e.Backdrop, e.Backdrop,
		e.Logo, JoinNames(e.Cast), JoinNames(e.Directors), e.Trailer, e.Popularity, e.Poster, e.Lang, e.Lang, e.Runtime, e.Runtime, e.CertAge, now, e.CollectionID, e.Collection, now, id)
	return err
}

// Runtime returns a movie's runtime at TMDb, in seconds (0 if unknown).
func (s *Store) Runtime(ctx context.Context, id int64) (int, error) {
	var min int
	err := s.db.QueryRowContext(ctx, `SELECT runtime FROM titles WHERE id = ?`, id).Scan(&min)
	return min * 60, err
}

// SetTrending replaces the "trending" ranking of a type (TMDb ids in order).
func (s *Store) SetTrending(ctx context.Context, kind string, tmdbIDs []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM trending WHERE tr_kind = ?`, kind); err != nil {
		return err
	}
	for i, id := range tmdbIDs {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO trending (tr_kind, tr_tmdb, tr_rank) VALUES (?, ?, ?)`, kind, id, i+1); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Trending returns the catalog titles present in TMDb trending, in order, without duplicate versions
// (the oldest record of the same TMDb title, found through the titles_tmdb index).
func (s *Store) Trending(ctx context.Context, f Filter, limit int) ([]Title, error) {
	w, args := f.where()
	// The "tmdb_id <> ''" conditions make the partial index titles_tmdb usable (otherwise: one lookup per title).
	q := `SELECT ` + cols + ` FROM trending JOIN titles ON tr_kind = kind AND tr_tmdb = tmdb_id AND tmdb_id <> ''
WHERE ` + w + ` AND NOT EXISTS (SELECT 1 FROM titles o WHERE o.kind = titles.kind AND o.tmdb_id = titles.tmdb_id AND o.tmdb_id <> '' AND o.id < titles.id)
ORDER BY tr_rank LIMIT ?`
	return s.query(ctx, q, append(args, limit)...)
}

// Tech returns a title's cached technical sheet (raw JSON, empty if never fetched).
func (s *Store) Tech(ctx context.Context, id int64) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT tech FROM titles WHERE id = ?`, id).Scan(&v)
	return v, err
}

func (s *Store) SetTech(ctx context.Context, id int64, tech string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE titles SET tech = ? WHERE id = ?`, tech, id)
	return err
}

// Episodes returns a series' cached episode list (JSON) and its save date.
func (s *Store) Episodes(ctx context.Context, id int64) (string, time.Time, error) {
	var v string
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT episodes, episodes_at FROM titles WHERE id = ?`, id).Scan(&v, &at)
	if err != nil || at == 0 {
		return v, time.Time{}, err
	}
	return v, time.Unix(at, 0), nil
}

// Sources returns a movie's cached sources (JSON) and their save date.
func (s *Store) Sources(ctx context.Context, id int64) (string, time.Time, error) {
	var v string
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT sources, sources_at FROM titles WHERE id = ?`, id).Scan(&v, &at)
	if err != nil || at == 0 {
		return v, time.Time{}, err
	}
	return v, time.Unix(at, 0), nil
}

func (s *Store) SetSources(ctx context.Context, id int64, sources string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE titles SET sources = ?, sources_at = ? WHERE id = ?`, sources, at.Unix(), id)
	return err
}

func (s *Store) SetEpisodes(ctx context.Context, id int64, episodes string, at time.Time) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE titles SET episodes = ?, episodes_at = ? WHERE id = ?`, episodes, at.Unix(), id); err != nil {
		return err
	}
	// Episode positions set aside at the account change: reattached as soon as their series is known.
	var pending int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM progress_pending WHERE season <> 0 OR number <> 0`).Scan(&pending); err == nil && pending > 0 {
		_, err = s.RelinkProgress(ctx)
		return err
	}
	return nil
}

// CollectionTitles returns the movies of a TMDb collection (saga) in the catalogue, in release order, one per TMDb
// title (the oldest record when the provider lists it twice).
func (s *Store) CollectionTitles(ctx context.Context, collectionID int64) ([]Title, error) {
	return s.query(ctx, `SELECT `+cols+` FROM titles WHERE collection_id = ? AND kind = 'movie'
AND NOT EXISTS (SELECT 1 FROM titles o WHERE o.kind = 'movie' AND o.tmdb_id = titles.tmdb_id AND o.tmdb_id <> '' AND o.id < titles.id)
ORDER BY CASE WHEN year > 0 THEN year ELSE 9999 END, name LIMIT 60`, collectionID)
}
