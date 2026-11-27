package store

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// Guide des programmes : les émissions des chaînes importées sur une fenêtre courte (quelques heures passées, un jour
// et demi à venir), remplacées en bloc à chaque import. epg_id est en minuscules (rapprochement avec channels.epg_id).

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

// GuideIDs renvoie les identifiants de guide des chaînes importées (en minuscules).
func (s *Store) GuideIDs(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT lower(epg_id) FROM channels WHERE epg_id <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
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

// NowNext renvoie, pour chaque identifiant de guide, l'émission en cours à at et la suivante (au plus deux, dans l'ordre).
func (s *Store) NowNext(ctx context.Context, at time.Time) (map[string][]Programme, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT epg_id, start, stop, title, description, category FROM (
		SELECT *, row_number() OVER (PARTITION BY epg_id ORDER BY start) AS n FROM programmes WHERE stop > ?
	) WHERE n <= 2 ORDER BY epg_id, start`, at.Unix())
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
