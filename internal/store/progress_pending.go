package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"time"
)

// Positions de lecture et « vu » gardés au changement de compte fournisseur (ticket #24), comme Ma liste : mises de
// côté avec ce qui identifie le titre d'une source à l'autre (identifiant TMDb, nom, année) et, pour un épisode, sa
// saison et son numéro (l'identifiant d'épisode du fournisseur change avec le compte), puis rattachées. Un film l'est
// dès la synchro ; un épisode quand la liste des épisodes de la série est connue (première ouverture de la série).

const progressPendingSchema = `CREATE TABLE IF NOT EXISTS progress_pending (
	profile_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
	kind       TEXT    NOT NULL,
	tmdb_id    TEXT    NOT NULL DEFAULT '',
	name       TEXT    NOT NULL,
	year       INTEGER NOT NULL DEFAULT 0,
	season     INTEGER NOT NULL DEFAULT 0,
	number     INTEGER NOT NULL DEFAULT 0,
	position_s INTEGER NOT NULL,
	duration_s INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	pended_at  INTEGER NOT NULL,
	PRIMARY KEY (profile_id, kind, tmdb_id, name, year, season, number)
)`

// episodeRef : saison et numéro d'un épisode, d'après la liste d'épisodes en cache d'une série.
type episodeRef struct{ season, number int }

// episodeMap lit la liste d'épisodes en cache (JSON) : identifiant du fournisseur → saison et numéro.
func episodeMap(raw string) map[string]episodeRef {
	var eps []struct {
		ID     int64 `json:"id"`
		Season int   `json:"season"`
		Number int   `json:"number"`
	}
	m := map[string]episodeRef{}
	if raw == "" || json.Unmarshal([]byte(raw), &eps) != nil {
		return m
	}
	for _, e := range eps {
		m[strconv.FormatInt(e.ID, 10)] = episodeRef{e.Season, e.Number}
	}
	return m
}

// pendProgress met de côté les positions de lecture (dans la transaction du changement de catalogue).
func pendProgress(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT p.profile_id, t.kind, t.tmdb_id, t.name, t.year, t.episodes, p.episode_key,
		p.position_s, p.duration_s, p.updated_at FROM progress p JOIN titles t ON t.id = p.title_id`)
	if err != nil {
		return err
	}
	type row struct {
		profile                    int64
		kind, tmdb, name, eps, key string
		year, pos, dur             int64
		updated                    int64
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.profile, &r.kind, &r.tmdb, &r.name, &r.year, &r.eps, &r.key, &r.pos, &r.dur, &r.updated); err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	maps := map[string]map[string]episodeRef{}
	now := time.Now().Unix()
	for _, r := range all {
		var ref episodeRef
		if r.key != "" {
			m, ok := maps[r.eps]
			if !ok {
				m = episodeMap(r.eps)
				maps[r.eps] = m
			}
			if ref, ok = m[r.key]; !ok {
				continue // épisode inconnu (liste jamais chargée) : impossible à retrouver chez l'autre fournisseur
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO progress_pending
			(profile_id, kind, tmdb_id, name, year, season, number, position_s, duration_s, updated_at, pended_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.profile, r.kind, r.tmdb, r.name, r.year, ref.season, ref.number, r.pos, r.dur, r.updated, now); err != nil {
			return err
		}
	}
	return nil
}

// RelinkProgress rattache les positions mises de côté aux titres du nouveau catalogue : films aussitôt, épisodes dès
// que la liste d'épisodes de leur série est en cache. Les entrées sans correspondance attendent 30 jours au plus.
func (s *Store) RelinkProgress(ctx context.Context) (int64, error) {
	type pending struct {
		rowid, profile, year, pos, dur, updated int64
		season, number                          int
		kind, tmdb, name                        string
	}
	rows, err := s.db.QueryContext(ctx, `SELECT rowid, profile_id, kind, tmdb_id, name, year, season, number,
		position_s, duration_s, updated_at FROM progress_pending`)
	if err != nil {
		return 0, err
	}
	var todo []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.rowid, &p.profile, &p.kind, &p.tmdb, &p.name, &p.year, &p.season, &p.number, &p.pos, &p.dur, &p.updated); err != nil {
			rows.Close()
			return 0, err
		}
		todo = append(todo, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var linked int64
	for _, p := range todo {
		id, err := s.matchTitle(ctx, p.kind, p.tmdb, p.name, p.year)
		if err != nil {
			return linked, err
		}
		if id == 0 {
			continue
		}
		key := ""
		if p.season != 0 || p.number != 0 {
			var raw string
			if err := s.db.QueryRowContext(ctx, `SELECT episodes FROM titles WHERE id = ?`, id).Scan(&raw); err != nil {
				return linked, err
			}
			for epID, ref := range episodeMap(raw) {
				if ref.season == p.season && ref.number == p.number {
					key = epID
					break
				}
			}
			if key == "" {
				continue // liste d'épisodes pas encore chargée (ou épisode absent) : on réessaiera
			}
		}
		// Une position plus récente déjà enregistrée sur le nouveau catalogue l'emporte.
		if _, err := s.db.ExecContext(ctx, `INSERT INTO progress (profile_id, title_id, episode_key, position_s, duration_s, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (profile_id, title_id, episode_key) DO UPDATE SET position_s = excluded.position_s,
				duration_s = excluded.duration_s, updated_at = excluded.updated_at
			WHERE excluded.updated_at > progress.updated_at`, p.profile, id, key, p.pos, p.dur, p.updated); err != nil {
			return linked, err
		}
		if _, err := s.db.ExecContext(ctx, `DELETE FROM progress_pending WHERE rowid = ?`, p.rowid); err != nil {
			return linked, err
		}
		linked++
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM progress_pending WHERE pended_at < ?`, time.Now().Add(-30*24*time.Hour).Unix())
	return linked, err
}
