package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Plusieurs fournisseurs (ticket #28). La source n° 1 est le compte réglé dans les réglages du serveur (assistant,
// panneau « Serveur ») ; les sources supplémentaires (n° 2, 3…) sont dans la table sources_extra.
//
// Les identifiants de flux gardés en base (publications, chaînes) portent leur source : clé = (n° − 1) × 2⁴⁰ +
// identifiant chez le fournisseur. Pour la source n° 1, la clé est l'identifiant du fournisseur, inchangé : Ma liste,
// positions, favoris et historique d'avant restent valables.

// SourceShift : décalage de l'identifiant de source dans une clé de flux.
const SourceShift = 40

// EncodeKey compose la clé d'un flux de la source sid (n° 1, 2…).
func EncodeKey(sid, key int64) int64 {
	if sid <= 1 {
		return key
	}
	return (sid-1)<<SourceShift | key
}

// DecodeKey rend la source (n° 1, 2…) et l'identifiant chez le fournisseur d'une clé de flux.
func DecodeKey(k int64) (sid, key int64) {
	return k>>SourceShift + 1, k & (1<<SourceShift - 1)
}

// KeyRange : clés de flux de la source sid, bornes comprises (purges par source).
func KeyRange(sid int64) (lo, hi int64) {
	return EncodeKey(sid, 0), EncodeKey(sid, 1<<SourceShift-1)
}

// ExtraSource : une source supplémentaire.
type ExtraSource struct {
	ID         int64  `json:"id"`
	Kind       string `json:"kind"` // xtream | m3u
	Name       string `json:"name"`
	URL        string `json:"url"`
	Username   string `json:"username,omitempty"`
	Password   string `json:"-"`
	UserAgent  string `json:"userAgent,omitempty"`
	MaxStreams int    `json:"maxStreams,omitempty"` // connexions simultanées ; 0 : celles du compte (Xtream) ou 1 (M3U)
	Position   int    `json:"position"`             // ordre de préférence (plus petit d'abord)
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

// ExtraSources renvoie les sources supplémentaires, dans l'ordre de préférence.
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

// ExtraSource renvoie une source supplémentaire (nil si inconnue).
func (s *Store) ExtraSource(ctx context.Context, id int64) (*ExtraSource, error) {
	var x ExtraSource
	err := s.db.QueryRowContext(ctx, `SELECT id, kind, name, url, username, password, user_agent, max_streams, position, enabled
		FROM sources_extra WHERE id = ?`, id).Scan(&x.ID, &x.Kind, &x.Name, &x.URL, &x.Username, &x.Password, &x.UserAgent, &x.MaxStreams, &x.Position, &x.Enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &x, err
}

// SaveExtraSource crée (ID 0 : n° suivant, au moins 2) ou modifie une source supplémentaire ; rend son n°.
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

// DeleteExtraSource retire une source supplémentaire et tout ce qui vient d'elle : publications, titres qui n'en ont
// plus d'autre, chaînes.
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
	// Titres sans plus aucune publication.
	if _, err := tx.ExecContext(ctx, `DELETE FROM titles WHERE NOT EXISTS (SELECT 1 FROM streams WHERE streams.title_id = titles.id)
		AND EXISTS (SELECT 1 FROM streams)`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sources_extra WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// StaleStreams compte, pour une source (bornes de clés lo-hi), ses publications d'un type et celles qu'une purge
// supprimerait (absentes depuis before).
func (s *Store) StaleStreams(ctx context.Context, kind string, lo, hi int64, before time.Time) (total, stale int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(seen_at < ?), 0) FROM streams
WHERE kind = ? AND stream_key BETWEEN ? AND ?`, before.Unix(), kind, lo, hi).Scan(&total, &stale)
	return total, stale, err
}

// PurgeSourceStreams retire les publications d'une source absentes depuis before, puis les titres qui n'ont plus
// aucune publication (toutes sources confondues).
func (s *Store) PurgeSourceStreams(ctx context.Context, kind string, lo, hi int64, before time.Time) (titles int64, err error) {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM streams WHERE kind = ? AND stream_key BETWEEN ? AND ? AND seen_at < ?`,
		kind, lo, hi, before.Unix()); err != nil {
		return 0, err
	}
	r, err := s.db.ExecContext(ctx, `DELETE FROM titles WHERE kind = ? AND NOT EXISTS (SELECT 1 FROM streams WHERE streams.title_id = titles.id)`, kind)
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// StaleSourceChannels compte les chaînes d'une source et celles absentes depuis before.
func (s *Store) StaleSourceChannels(ctx context.Context, lo, hi int64, before time.Time) (total, stale int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(seen_at < ?), 0) FROM channels WHERE stream_key BETWEEN ? AND ?`,
		before.Unix(), lo, hi).Scan(&total, &stale)
	return total, stale, err
}

// PurgeSourceChannels retire les chaînes d'une source absentes depuis before.
func (s *Store) PurgeSourceChannels(ctx context.Context, lo, hi int64, before time.Time) (int64, error) {
	r, err := s.db.ExecContext(ctx, `DELETE FROM channels WHERE stream_key BETWEEN ? AND ? AND seen_at < ?`, lo, hi, before.Unix())
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// SourceCounts compte les titres (ayant au moins une publication de cette source) et les chaînes d'une source.
func (s *Store) SourceCounts(ctx context.Context, lo, hi int64) (titles, channels int, err error) {
	if err = s.db.QueryRowContext(ctx, `SELECT count(DISTINCT title_id) FROM streams WHERE stream_key BETWEEN ? AND ?`, lo, hi).Scan(&titles); err != nil {
		return
	}
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM channels WHERE stream_key BETWEEN ? AND ?`, lo, hi).Scan(&channels)
	return
}
