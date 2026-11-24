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

// PendingEnrich liste les titres avec un id TMDb pas encore enrichis.
func (s *Store) PendingEnrich(ctx context.Context, limit int) ([]EnrichTarget, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, tmdb_id FROM titles WHERE tmdb_id <> '' AND enriched_at = 0 ORDER BY kind, id LIMIT ?`, limit)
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
}

// SetEnriched applique les métadonnées TMDb ; un champ descriptif vide garde la valeur existante.
func (s *Store) SetEnriched(ctx context.Context, id int64, e *Enrichment) error {
	now := time.Now().Unix()
	if e == nil {
		_, err := s.db.ExecContext(ctx, `UPDATE titles SET enriched_at = ? WHERE id = ?`, now, id)
		return err
	}
	_, err := s.db.ExecContext(ctx, `
UPDATE titles SET
	description = CASE WHEN ? <> '' THEN ? ELSE description END,
	genres      = CASE WHEN ? <> '' THEN ? ELSE genres END,
	rating      = CASE WHEN rating = 0 THEN ? ELSE rating END,
	poster      = CASE WHEN poster = '' THEN ? ELSE poster END,
	backdrop    = CASE WHEN ? <> '' THEN ? ELSE backdrop END,
	logo = ?, cast_names = ?, directors = ?, trailer = ?, popularity = ?,
	enriched_at = ?
WHERE id = ?`,
		e.Description, e.Description, e.Genres, e.Genres, e.Rating, e.Poster, e.Backdrop, e.Backdrop,
		e.Logo, JoinNames(e.Cast), JoinNames(e.Directors), e.Trailer, e.Popularity, now, id)
	return err
}
