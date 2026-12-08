package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
)

// Catalogue reads for the Xtream Codes output (ticket #230): third-party players load a whole catalogue at once.

// CatalogTitles returns every listed title of a kind (with a poster or backdrop), newest first.
func (s *Store) CatalogTitles(ctx context.Context, kind string) ([]Title, error) {
	return s.PageItems(ctx, Filter{Kind: kind}, "added", 1<<30, 0)
}

// Containers returns a container (file extension) per title of a kind, from one of its versions.
func (s *Store) Containers(ctx context.Context, kind string) (map[int64]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT title_id, max(container) FROM streams WHERE kind = ? GROUP BY title_id`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var c string
		if err := rows.Scan(&id, &c); err != nil {
			return nil, err
		}
		out[id] = c
	}
	return out, rows.Err()
}

// EpisodeSeries returns the series whose cached episode list holds this episode id (0 if none): a player plays an
// episode by its id alone, after reading the series' episodes.
func (s *Store) EpisodeSeries(ctx context.Context, episodeID int64) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM titles WHERE kind = 'series' AND episodes LIKE ? LIMIT 1`,
		`%"id":`+strconv.FormatInt(episodeID, 10)+`,%`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}
