package store

import (
	"context"
	"time"
)

// Historique des lectures (phase 4.4) : une ligne par lecture terminée. Le nom du compte et du titre sont recopiés :
// l'historique reste lisible après la suppression d'un compte ou le retrait d'un titre du catalogue.

const historySchema = `CREATE TABLE IF NOT EXISTS history (
	id         INTEGER PRIMARY KEY,
	play_key   TEXT    NOT NULL,              -- lecture (compte + titre ou chaîne), pour fusionner les reprises
	user_id    INTEGER,
	username   TEXT    NOT NULL,
	kind       TEXT    NOT NULL,              -- movie | series | live
	title_id   INTEGER NOT NULL DEFAULT 0,    -- titre (films, séries) ou chaîne (stream_key)
	name       TEXT    NOT NULL,              -- titre ou chaîne
	detail     TEXT    NOT NULL DEFAULT '',   -- épisode (S2E7)
	device     TEXT    NOT NULL DEFAULT '',
	started_at INTEGER NOT NULL,
	ended_at   INTEGER NOT NULL,
	seconds    INTEGER NOT NULL DEFAULT 0
)`

// historyMerge : une lecture reprise dans ce délai (saut du lecteur natif, coupure brève) prolonge la ligne précédente.
const historyMerge = 2 * time.Minute

// HistoryEntry est une lecture terminée.
type HistoryEntry struct {
	ID        int64  `json:"id"`
	Key       string `json:"-"`
	UserID    int64  `json:"userId,omitempty"`
	Username  string `json:"user"`
	Kind      string `json:"kind"`
	TitleID   int64  `json:"titleId,omitempty"`
	Name      string `json:"name"`
	Detail    string `json:"detail,omitempty"`
	Device    string `json:"device,omitempty"`
	StartedAt int64  `json:"startedAt"`
	EndedAt   int64  `json:"endedAt"`
	Seconds   int64  `json:"seconds"`
}

// AddHistory enregistre une lecture terminée, ou prolonge la précédente si c'est sa reprise.
func (s *Store) AddHistory(ctx context.Context, e HistoryEntry) error {
	secs := e.EndedAt - e.StartedAt
	if secs < 0 {
		secs = 0
	}
	r, err := s.db.ExecContext(ctx, `UPDATE history SET ended_at = ?, seconds = seconds + ?, detail = ?
		WHERE id = (SELECT id FROM history WHERE play_key = ? AND ended_at >= ? ORDER BY ended_at DESC LIMIT 1)`,
		e.EndedAt, secs, e.Detail, e.Key, e.StartedAt-int64(historyMerge.Seconds()))
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n > 0 {
		return nil
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO history (play_key, user_id, username, kind, title_id, name, detail, device, started_at, ended_at, seconds)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.Key, e.UserID, e.Username, e.Kind, e.TitleID, e.Name, e.Detail, e.Device, e.StartedAt, e.EndedAt, secs)
	return err
}

// History renvoie les lectures les plus récentes, d'un compte (userID ≠ 0) ou de tous.
func (s *Store) History(ctx context.Context, userID int64, limit int) ([]HistoryEntry, error) {
	q := `SELECT id, coalesce(user_id, 0), username, kind, title_id, name, detail, device, started_at, ended_at, seconds FROM history`
	args := []any{}
	if userID != 0 {
		q += ` WHERE user_id = ?`
		args = append(args, userID)
	}
	q += ` ORDER BY started_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HistoryEntry{}
	for rows.Next() {
		var e HistoryEntry
		if err := rows.Scan(&e.ID, &e.UserID, &e.Username, &e.Kind, &e.TitleID, &e.Name, &e.Detail, &e.Device, &e.StartedAt, &e.EndedAt, &e.Seconds); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// TopItem est un titre (ou une chaîne) parmi les plus regardés.
type TopItem struct {
	Kind    string `json:"kind"`
	TitleID int64  `json:"titleId,omitempty"`
	Name    string `json:"name"`
	Plays   int    `json:"plays"`
	Viewers int    `json:"viewers"`
	Seconds int64  `json:"seconds"`
}

// TopWatched classe les titres et chaînes par temps de visionnage depuis since (lectures de plus d'une minute).
func (s *Store) TopWatched(ctx context.Context, since time.Time, limit int) ([]TopItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT kind, title_id, max(name), count(*), count(DISTINCT username), sum(seconds)
		FROM history WHERE started_at >= ? AND seconds >= 60
		GROUP BY kind, title_id, CASE WHEN title_id = 0 THEN name ELSE '' END
		ORDER BY sum(seconds) DESC LIMIT ?`, since.Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TopItem{}
	for rows.Next() {
		var t TopItem
		if err := rows.Scan(&t.Kind, &t.TitleID, &t.Name, &t.Plays, &t.Viewers, &t.Seconds); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
