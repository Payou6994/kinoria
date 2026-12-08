package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Playback history (phase 4.4): one row per finished playback. Account and title names are copied:
// the history stays readable after an account is deleted or a title is removed from the catalog.

const historySchema = `CREATE TABLE IF NOT EXISTS history (
	id         INTEGER PRIMARY KEY,
	play_key   TEXT    NOT NULL,              -- playback (account + title or channel), to merge resumes
	user_id    INTEGER,
	username   TEXT    NOT NULL,
	kind       TEXT    NOT NULL,              -- movie | series | live
	title_id   INTEGER NOT NULL DEFAULT 0,    -- title (movies, series) or channel (stream_key)
	name       TEXT    NOT NULL,              -- title or channel
	detail     TEXT    NOT NULL DEFAULT '',   -- episode (S2E7)
	device     TEXT    NOT NULL DEFAULT '',
	started_at INTEGER NOT NULL,
	ended_at   INTEGER NOT NULL,
	seconds    INTEGER NOT NULL DEFAULT 0
)`

// historyMerge: a playback resumed within this delay (native player jump, brief cut) extends the previous row.
const historyMerge = 2 * time.Minute

// HistoryEntry is a finished playback.
type HistoryEntry struct {
	ID       int64  `json:"id"`
	Key      string `json:"-"`
	UserID   int64  `json:"userId,omitempty"`
	Username string `json:"user"`
	Kind     string `json:"kind"`
	TitleID  int64  `json:"titleId,omitempty"`
	Name     string `json:"name"`
	Detail   string `json:"detail,omitempty"`
	Device   string `json:"device,omitempty"`
	// ProfileID: profile that watched (0 before profiles were recorded); orders the channels by use.
	ProfileID int64 `json:"-"`
	StartedAt int64 `json:"startedAt"`
	EndedAt   int64 `json:"endedAt"`
	Seconds   int64 `json:"seconds"`
}

// AddHistory records a finished playback, or extends the previous one if it is its resume.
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
	_, err = s.db.ExecContext(ctx, `INSERT INTO history (play_key, user_id, username, kind, title_id, name, detail, device, started_at, ended_at, seconds, profile_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.Key, e.UserID, e.Username, e.Kind, e.TitleID, e.Name, e.Detail, e.Device, e.StartedAt, e.EndedAt, secs, e.ProfileID)
	return err
}

// History returns the most recent playbacks, of one account (userID ≠ 0) or of all.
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

// TopItem is a title (or a channel) among the most watched.
type TopItem struct {
	Kind    string `json:"kind"`
	TitleID int64  `json:"titleId,omitempty"`
	Name    string `json:"name"`
	Plays   int    `json:"plays"`
	Viewers int    `json:"viewers"`
	Seconds int64  `json:"seconds"`
}

// TopWatched ranks titles and channels by watch time since since (playbacks longer than one minute).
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

// channelUseWindow: how far back the watched time counts when ordering the channels.
const channelUseWindow = 90 * 24 * time.Hour

// ChannelUse returns the seconds each channel was watched by a profile over the last months; rows from before
// profiles were recorded count for the account's profiles.
func (s *Store) ChannelUse(ctx context.Context, userID, profileID int64) (map[int64]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT title_id, sum(seconds) FROM history
		WHERE kind = 'live' AND ended_at >= ? AND (profile_id = ? OR (profile_id = 0 AND user_id = ?))
		GROUP BY title_id HAVING sum(seconds) >= 60`, time.Now().Add(-channelUseWindow).Unix(), profileID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var key, secs int64
		if err := rows.Scan(&key, &secs); err != nil {
			return nil, err
		}
		out[key] = secs
	}
	return out, rows.Err()
}

// LastLive returns the channel a profile last watched live (not a replay) and when it stopped, if that was after
// since: another device can resume it there from the archive (ticket #231).
func (s *Store) LastLive(ctx context.Context, userID, profileID int64, since time.Time) (channel int64, ended time.Time, ok bool, err error) {
	var at int64
	err = s.db.QueryRowContext(ctx, `SELECT title_id, ended_at FROM history
		WHERE kind = 'live' AND detail = '' AND ended_at >= ? AND (profile_id = ? OR (profile_id = 0 AND user_id = ?))
		ORDER BY ended_at DESC LIMIT 1`, since.Unix(), profileID, userID).Scan(&channel, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, time.Time{}, false, nil
	}
	if err != nil {
		return 0, time.Time{}, false, err
	}
	return channel, time.Unix(at, 0), true, nil
}
