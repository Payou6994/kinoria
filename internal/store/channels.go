package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// TV en direct : les chaînes du compte (une ligne par chaîne du fournisseur) et les favoris de chaque profil.
// Les favoris gardent le nom de la chaîne : après un changement de source (identifiants différents), ils sont
// rattachés aux nouvelles chaînes de même nom (RelinkFavorites).

const channelsSchema = `CREATE TABLE IF NOT EXISTS channels (
	stream_key INTEGER PRIMARY KEY,           -- stream_id chez la source
	num        INTEGER NOT NULL DEFAULT 0,    -- numéro chez le fournisseur (ordre d'affichage)
	name       TEXT    NOT NULL,              -- nom nettoyé
	raw_name   TEXT    NOT NULL DEFAULT '',   -- nom brut chez le fournisseur
	logo       TEXT    NOT NULL DEFAULT '',   -- adresse chez la source : jamais envoyée au navigateur
	category   TEXT    NOT NULL DEFAULT '',
	epg_id     TEXT    NOT NULL DEFAULT '',
	archive    INTEGER NOT NULL DEFAULT 0,
	seen_at    INTEGER NOT NULL
)`

const favoritesSchema = `CREATE TABLE IF NOT EXISTS channel_favorites (
	profile_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
	stream_key INTEGER NOT NULL,
	name       TEXT    NOT NULL DEFAULT '',
	added_at   INTEGER NOT NULL,
	PRIMARY KEY (profile_id, stream_key)
)`

// Channel est une chaîne enregistrée.
type Channel struct {
	Key      int64
	Num      int
	Name     string
	RawName  string
	Logo     string
	Category string
	EPGID    string
	Archive  bool
}

// UpsertChannels enregistre les chaînes reçues et marque leur présence (seen_at) pour la purge de fin de synchro.
func (s *Store) UpsertChannels(ctx context.Context, chs []Channel, seen time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO channels (stream_key, num, name, raw_name, logo, category, epg_id, archive, seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (stream_key) DO UPDATE SET num = excluded.num, name = excluded.name, raw_name = excluded.raw_name,
			logo = excluded.logo, category = excluded.category, epg_id = excluded.epg_id, archive = excluded.archive,
			seen_at = excluded.seen_at`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, c := range chs {
		if _, err := stmt.ExecContext(ctx, c.Key, c.Num, c.Name, c.RawName, c.Logo, c.Category, c.EPGID, c.Archive, seen.Unix()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// StaleChannels compte les chaînes enregistrées et celles qui n'ont pas été vues depuis before.
func (s *Store) StaleChannels(ctx context.Context, before time.Time) (total, stale int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(seen_at < ?), 0) FROM channels`, before.Unix()).Scan(&total, &stale)
	return
}

// PurgeChannels retire les chaînes qui n'ont pas été vues depuis before.
func (s *Store) PurgeChannels(ctx context.Context, before time.Time) (int64, error) {
	r, err := s.db.ExecContext(ctx, `DELETE FROM channels WHERE seen_at < ?`, before.Unix())
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// DropChannels retire des chaînes précises (catégories exclues par l'administrateur).
func (s *Store) DropChannels(ctx context.Context, keys []int64) (int64, error) {
	var n int64
	for _, k := range keys {
		r, err := s.db.ExecContext(ctx, `DELETE FROM channels WHERE stream_key = ?`, k)
		if err != nil {
			return n, err
		}
		d, _ := r.RowsAffected()
		n += d
	}
	return n, nil
}

const channelCols = `stream_key, num, name, raw_name, logo, category, epg_id, archive`

func scanChannel(sc interface{ Scan(...any) error }) (Channel, error) {
	var c Channel
	err := sc.Scan(&c.Key, &c.Num, &c.Name, &c.RawName, &c.Logo, &c.Category, &c.EPGID, &c.Archive)
	return c, err
}

// Channels renvoie toutes les chaînes, dans l'ordre du fournisseur (numéro, puis nom ; sans numéro à la fin).
func (s *Store) Channels(ctx context.Context) ([]Channel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+channelCols+` FROM channels ORDER BY num = 0, num, name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Channel{}
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Channel renvoie une chaîne (ok faux si elle est inconnue).
func (s *Store) Channel(ctx context.Context, key int64) (Channel, bool, error) {
	c, err := scanChannel(s.db.QueryRowContext(ctx, `SELECT `+channelCols+` FROM channels WHERE stream_key = ?`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return Channel{}, false, nil
	}
	return c, err == nil, err
}

// ChannelVersions renvoie les autres chaînes du même identifiant de guide (versions FHD, HD, SD d'une même chaîne),
// sans la chaîne elle-même ; aucune si l'identifiant est vide.
func (s *Store) ChannelVersions(ctx context.Context, c Channel) ([]Channel, error) {
	out := []Channel{}
	if c.EPGID == "" {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+channelCols+` FROM channels WHERE epg_id = ? COLLATE NOCASE AND stream_key <> ?`, c.EPGID, c.Key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		v, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ChannelCategoryCounts compte les chaînes importées par catégorie du fournisseur.
func (s *Store) ChannelCategoryCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT category, count(*) FROM channels GROUP BY category`)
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

// ChannelFavorites renvoie les chaînes favorites d'un profil, de la plus récemment ajoutée à la plus ancienne.
func (s *Store) ChannelFavorites(ctx context.Context, profile int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT stream_key FROM channel_favorites WHERE profile_id = ? ORDER BY added_at DESC`, profile)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var k int64
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// SetChannelFavorite ajoute ou retire une chaîne des favoris d'un profil. found est faux si la chaîne est inconnue.
func (s *Store) SetChannelFavorite(ctx context.Context, profile, key int64, fav bool) (found bool, err error) {
	if !fav {
		_, err = s.db.ExecContext(ctx, `DELETE FROM channel_favorites WHERE profile_id = ? AND stream_key = ?`, profile, key)
		return true, err
	}
	c, ok, err := s.Channel(ctx, key)
	if err != nil || !ok {
		return false, err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO channel_favorites (profile_id, stream_key, name, added_at) VALUES (?, ?, ?, ?)
		ON CONFLICT DO NOTHING`, profile, key, c.Name, time.Now().Unix())
	return true, err
}

// RelinkFavorites rattache les favoris dont la chaîne n'existe plus (changement de source, renumérotation) à une
// chaîne de même nom. Renvoie le nombre de favoris rattachés.
func (s *Store) RelinkFavorites(ctx context.Context) (int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.profile_id, f.stream_key, f.name FROM channel_favorites f
		WHERE f.name <> '' AND NOT EXISTS (SELECT 1 FROM channels c WHERE c.stream_key = f.stream_key)`)
	if err != nil {
		return 0, err
	}
	type orphan struct {
		profile, key int64
		name         string
	}
	var todo []orphan
	for rows.Next() {
		var o orphan
		if err := rows.Scan(&o.profile, &o.key, &o.name); err != nil {
			rows.Close()
			return 0, err
		}
		todo = append(todo, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(todo) == 0 {
		return 0, err
	}
	chs, err := s.Channels(ctx)
	if err != nil {
		return 0, err
	}
	byName := map[string]int64{}
	for _, c := range chs {
		if f := fold(c.Name); f != "" {
			if _, ok := byName[f]; !ok {
				byName[f] = c.Key
			}
		}
	}
	var linked int64
	for _, o := range todo {
		key, ok := byName[fold(o.name)]
		if !ok {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE OR IGNORE channel_favorites SET stream_key = ? WHERE profile_id = ? AND stream_key = ?`,
			key, o.profile, o.key); err != nil {
			return linked, err
		}
		linked++
	}
	return linked, nil
}
