package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// TMDb recommendations per title (ticket #25), cached: "because you watched…".

const recsSchema = `
CREATE TABLE IF NOT EXISTS recs (
	rec_kind   TEXT    NOT NULL,
	rec_source TEXT    NOT NULL,
	rec_tmdb   TEXT    NOT NULL,
	rec_rank   INTEGER NOT NULL,
	PRIMARY KEY (rec_kind, rec_source, rec_tmdb)
);
CREATE TABLE IF NOT EXISTS recs_fetched (
	rf_kind   TEXT    NOT NULL,
	rf_source TEXT    NOT NULL,
	rf_at     INTEGER NOT NULL,
	PRIMARY KEY (rf_kind, rf_source)
);`

// RecsFetched: date of the last fetch of a TMDb title's recommendations (zero: never).
func (s *Store) RecsFetched(ctx context.Context, kind, tmdbID string) (time.Time, error) {
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT rf_at FROM recs_fetched WHERE rf_kind = ? AND rf_source = ?`, kind, tmdbID).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil // not fetched yet
	}
	if err != nil {
		return time.Time{}, err
	}
	return time.Unix(at, 0), nil
}

// SetRecs saves the recommendations of a TMDb title (replaces the previous ones).
func (s *Store) SetRecs(ctx context.Context, kind, tmdbID string, ids []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM recs WHERE rec_kind = ? AND rec_source = ?`, kind, tmdbID); err != nil {
		return err
	}
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO recs (rec_kind, rec_source, rec_tmdb, rec_rank) VALUES (?, ?, ?, ?)`, kind, tmdbID, id, i+1); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO recs_fetched (rf_kind, rf_source, rf_at) VALUES (?, ?, ?)
		ON CONFLICT (rf_kind, rf_source) DO UPDATE SET rf_at = excluded.rf_at`, kind, tmdbID, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// Recommended returns the catalog titles recommended for a TMDb title, in TMDb order, one version per
// title, without those the profile has already started or watched (all versions).
func (s *Store) Recommended(ctx context.Context, profile int64, kind, tmdbID string, limit int) ([]Title, error) {
	f := Filter{Kind: kind}
	w, args := f.where()
	q := `SELECT ` + cols + ` FROM recs JOIN titles ON rec_kind = kind AND rec_tmdb = tmdb_id AND tmdb_id <> ''
WHERE rec_source = ? AND ` + w + `
AND NOT EXISTS (SELECT 1 FROM titles o WHERE o.kind = titles.kind AND o.tmdb_id = titles.tmdb_id AND o.tmdb_id <> '' AND o.id < titles.id)
AND NOT EXISTS (SELECT 1 FROM progress p JOIN titles pt ON pt.id = p.title_id
	WHERE p.profile_id = ? AND pt.kind = titles.kind AND pt.tmdb_id = titles.tmdb_id)
ORDER BY rec_rank LIMIT ?`
	all := append([]any{tmdbID}, args...)
	return s.query(ctx, q, append(all, profile, limit)...)
}

// RecentlyWatched returns the last titles watched by a profile (at least 5 minutes, or finished), with a
// TMDb record, from most recent to oldest: sources of the recommendations.
func (s *Store) RecentlyWatched(ctx context.Context, profile int64, limit int) ([]Title, error) {
	q := `SELECT ` + cols + ` FROM titles JOIN (
	SELECT title_id, max(updated_at) AS last FROM progress
	WHERE profile_id = ? AND (position_s >= 300 OR (duration_s > 0 AND position_s * 100 >= duration_s * 90))
	GROUP BY title_id) p ON p.title_id = titles.id
WHERE titles.tmdb_id <> '' ORDER BY p.last DESC LIMIT ?`
	return s.query(ctx, q, profile, limit)
}
