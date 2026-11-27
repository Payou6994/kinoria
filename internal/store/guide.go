package store

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// Guide des programmes : les émissions des chaînes importées sur une fenêtre courte (quelques heures passées, un jour
// et demi à venir), remplacées en bloc à chaque import. epg_id est la clé de la chaîne (GuideKey).

const guideSchema = `CREATE TABLE IF NOT EXISTS programmes (
	epg_id      TEXT    NOT NULL,
	start       INTEGER NOT NULL,
	stop        INTEGER NOT NULL,
	title       TEXT    NOT NULL,
	description TEXT    NOT NULL DEFAULT '',
	category    TEXT    NOT NULL DEFAULT ''
)`

const guideAtKey = "guide_at"

// Programme est une émission enregistrée.
type Programme struct {
	EPGID       string    `json:"-"`
	Start       time.Time `json:"start"`
	Stop        time.Time `json:"stop"`
	Title       string    `json:"title"`
	Description string    `json:"description,omitempty"`
	Category    string    `json:"category,omitempty"`
}

// GuideKey est la clé sous laquelle les programmes d'une chaîne sont rangés : son identifiant de guide en minuscules,
// ou « ch:<id> » quand la chaîne n'en a pas (programmes trouvés par son nom dans un guide externe).
func GuideKey(c Channel) string {
	if c.EPGID != "" {
		return strings.ToLower(c.EPGID)
	}
	return "ch:" + strconv.FormatInt(c.Key, 10)
}

// ReplaceGuide remplace tout le guide par ces programmes et note la date de l'import.
func (s *Store) ReplaceGuide(ctx context.Context, progs []Programme, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM programmes`); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO programmes (epg_id, start, stop, title, description, category) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, p := range progs {
		if _, err := stmt.ExecContext(ctx, strings.ToLower(p.EPGID), p.Start.Unix(), p.Stop.Unix(), p.Title, p.Description, p.Category); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		guideAtKey, strconv.FormatInt(at.Unix(), 10)); err != nil {
		return err
	}
	return tx.Commit()
}

// SetGuideAt note un import du guide sans toucher aux programmes (guide reçu vide : on garde l'ancien, sans le
// relire à chaque synchro).
func (s *Store) SetGuideAt(ctx context.Context, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		guideAtKey, strconv.FormatInt(at.Unix(), 10))
	return err
}

// ChannelNowNext renvoie l'émission en cours et la suivante d'une seule chaîne, avec leurs résumés.
func (s *Store) ChannelNowNext(ctx context.Context, key string, at time.Time) ([]Programme, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT epg_id, start, stop, title, description, category FROM programmes
		WHERE epg_id = ? AND stop > ? ORDER BY start LIMIT 2`, key, at.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Programme
	for rows.Next() {
		var p Programme
		var start, stop int64
		if err := rows.Scan(&p.EPGID, &start, &stop, &p.Title, &p.Description, &p.Category); err != nil {
			return nil, err
		}
		p.Start, p.Stop = time.Unix(start, 0), time.Unix(stop, 0)
		out = append(out, p)
	}
	return out, rows.Err()
}

// GuideAt renvoie la date du dernier import du guide (zéro s'il n'y en a jamais eu).
func (s *Store) GuideAt(ctx context.Context) time.Time {
	var v string
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, guideAtKey).Scan(&v); err != nil {
		return time.Time{}
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	return time.Unix(n, 0)
}

// NowNext renvoie, pour chaque identifiant de guide, l'émission en cours à at et la suivante (au plus deux, dans
// l'ordre), sans leurs résumés (liste des chaînes : réponse légère). Seules les émissions des 6 h à venir sont lues.
func (s *Store) NowNext(ctx context.Context, at time.Time) (map[string][]Programme, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT epg_id, start, stop, title, '', category FROM (
		SELECT epg_id, start, stop, title, category, row_number() OVER (PARTITION BY epg_id ORDER BY start) AS n
		FROM programmes WHERE stop > ? AND start < ?
	) WHERE n <= 2 ORDER BY epg_id, start`, at.Unix(), at.Add(6*time.Hour).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Programme{}
	for rows.Next() {
		var p Programme
		var start, stop int64
		if err := rows.Scan(&p.EPGID, &start, &stop, &p.Title, &p.Description, &p.Category); err != nil {
			return nil, err
		}
		p.Start, p.Stop = time.Unix(start, 0), time.Unix(stop, 0)
		out[p.EPGID] = append(out[p.EPGID], p)
	}
	return out, rows.Err()
}

// Schedule renvoie les émissions des clés de guide données qui chevauchent [from, to), par clé et dans l'ordre.
func (s *Store) Schedule(ctx context.Context, keys []string, from, to time.Time) (map[string][]Programme, error) {
	out := map[string][]Programme{}
	if len(keys) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(keys)+2)
	marks := make([]string, len(keys))
	for i, k := range keys {
		marks[i] = "?"
		args = append(args, k)
	}
	args = append(args, to.Unix(), from.Unix())
	// Seuls des « ? » sont ajoutés à la requête ; les valeurs passent en paramètres.
	query := `SELECT epg_id, start, stop, title, description, category FROM programmes
		WHERE epg_id IN (` + strings.Join(marks, ",") + `) AND start < ? AND stop > ? ORDER BY epg_id, start` // #nosec G202 -- marqueurs « ? » uniquement
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p Programme
		var start, stop int64
		if err := rows.Scan(&p.EPGID, &start, &stop, &p.Title, &p.Description, &p.Category); err != nil {
			return nil, err
		}
		p.Start, p.Stop = time.Unix(start, 0), time.Unix(stop, 0)
		out[p.EPGID] = append(out[p.EPGID], p)
	}
	return out, rows.Err()
}
