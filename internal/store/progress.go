package store

import (
	"context"
	"time"
)

// Progress is a profile's playback position in a movie, or in an episode of a series (Episode = the episode's id
// at the source).
type Progress struct {
	TitleID   int64  `json:"titleId"`
	Episode   string `json:"episode,omitempty"`
	Position  int    `json:"position"` // seconds
	Duration  int    `json:"duration"` // seconds (0 if unknown)
	Finished  bool   `json:"finished"`
	UpdatedAt int64  `json:"updatedAt"` // milliseconds
}

// MinResume: below this position (seconds), playback is considered not to have really started.
const MinResume = 30

// Finished reports that a movie or an episode was watched up to the credits: less than 5% of the runtime remains,
// and at least 90 seconds are tolerated for short episodes.
func Finished(position, duration int) bool {
	if duration <= 0 {
		return false
	}
	rest := max(90, duration/20)
	return duration-position <= rest
}

// SaveProgress saves a profile's playback position. A position near the start does not erase a more advanced
// position (playback restarted then left right away), unless the title was finished: it is then rewatched from the start.
func (s *Store) SaveProgress(ctx context.Context, profile, title int64, episode string, position, duration int) error {
	position, duration = max(0, position), max(0, duration)
	var oldPos, oldDur int
	err := s.db.QueryRowContext(ctx, `SELECT position_s, duration_s FROM progress WHERE profile_id = ? AND title_id = ? AND episode_key = ?`,
		profile, title, episode).Scan(&oldPos, &oldDur)
	if err == nil {
		if duration == 0 {
			duration = oldDur
		}
		if position < MinResume && oldPos >= MinResume && !Finished(oldPos, oldDur) {
			position = oldPos
		}
	}
	if duration > 0 && position > duration {
		position = duration
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO progress (profile_id, title_id, episode_key, position_s, duration_s, updated_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (profile_id, title_id, episode_key) DO UPDATE SET
			position_s = excluded.position_s, duration_s = excluded.duration_s, updated_at = excluded.updated_at`,
		profile, title, episode, position, duration, time.Now().UnixMilli())
	return err
}

// TitleProgress returns a profile's positions in a title, most recent first.
func (s *Store) TitleProgress(ctx context.Context, profile, title int64) ([]Progress, error) {
	return s.progress(ctx, `SELECT title_id, episode_key, position_s, duration_s, updated_at FROM progress
		WHERE profile_id = ? AND title_id = ? ORDER BY updated_at DESC`, profile, title)
}

// LatestProgress returns, for each title started by the profile, its most recent position (the last episode
// watched for a series), from most recent to oldest.
func (s *Store) LatestProgress(ctx context.Context, profile int64, limit int) ([]Progress, error) {
	return s.progress(ctx, `SELECT title_id, episode_key, position_s, duration_s, updated_at FROM (
			SELECT *, row_number() OVER (PARTITION BY title_id ORDER BY updated_at DESC, rowid DESC) AS n
			FROM progress WHERE profile_id = ?
		) WHERE n = 1 ORDER BY updated_at DESC LIMIT ?`, profile, limit)
}

// DeleteProgress forgets a profile's progress in a title (removal from "Continue watching").
func (s *Store) DeleteProgress(ctx context.Context, profile, title int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM progress WHERE profile_id = ? AND title_id = ?`, profile, title)
	return err
}

func (s *Store) progress(ctx context.Context, q string, args ...any) ([]Progress, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Progress{}
	for rows.Next() {
		var p Progress
		if err := rows.Scan(&p.TitleID, &p.Episode, &p.Position, &p.Duration, &p.UpdatedAt); err != nil {
			return nil, err
		}
		p.Finished = Finished(p.Position, p.Duration)
		out = append(out, p)
	}
	return out, rows.Err()
}

// MarkWatched marks as watched a movie (key "") or episodes (keys = episode ids), in the given order.
// durations gives the known runtime of each key (0 if unknown: an already saved runtime is then kept).
// Each mark is dated one millisecond after the previous one: the last episode of the list becomes the most
// recent, which "Continue watching" uses to offer what comes next.
func (s *Store) MarkWatched(ctx context.Context, profile, title int64, keys []string, durations []int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	for i, k := range keys {
		d := 0
		if i < len(durations) {
			d = durations[i]
		}
		d = max(d, 1)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO progress (profile_id, title_id, episode_key, position_s, duration_s, updated_at) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (profile_id, title_id, episode_key) DO UPDATE SET
				duration_s = CASE WHEN excluded.duration_s > 1 THEN excluded.duration_s ELSE max(progress.duration_s, 1) END,
				position_s = CASE WHEN excluded.duration_s > 1 THEN excluded.duration_s ELSE max(progress.duration_s, 1) END,
				updated_at = excluded.updated_at`,
			profile, title, k, d, d, now+int64(i)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Unwatch erases a profile's progress on keys of a title (all if keys is empty): the movie or the
// episodes become "not watched" again.
func (s *Store) Unwatch(ctx context.Context, profile, title int64, keys []string) error {
	if len(keys) == 0 {
		return s.DeleteProgress(ctx, profile, title)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, k := range keys {
		if _, err := tx.ExecContext(ctx, `DELETE FROM progress WHERE profile_id = ? AND title_id = ? AND episode_key = ?`, profile, title, k); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// WatchedTitles returns the titles watched by a profile: finished movies, series whose known episodes (cached)
// are all finished.
func (s *Store) WatchedTitles(ctx context.Context, profile int64) ([]int64, error) {
	// Episode count read once per series, not once per watched episode (ticket #158).
	rows, err := s.db.QueryContext(ctx, `
		WITH watched AS (SELECT DISTINCT title_id FROM progress WHERE profile_id = ?),
		counts AS (SELECT t.id, t.kind, CASE WHEN t.kind = 'series' AND json_valid(t.episodes) THEN json_array_length(t.episodes) ELSE 0 END AS total
			FROM titles t JOIN watched w ON w.title_id = t.id)
		SELECT p.title_id, c.kind, p.position_s, p.duration_s, c.total
		FROM progress p JOIN counts c ON c.id = p.title_id WHERE p.profile_id = ?`, profile, profile)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type acc struct{ finished, total int }
	series := map[int64]*acc{}
	out := []int64{}
	for rows.Next() {
		var id int64
		var kind string
		var pos, dur, total int
		if err := rows.Scan(&id, &kind, &pos, &dur, &total); err != nil {
			return nil, err
		}
		done := Finished(pos, dur)
		if kind == "movie" {
			if done {
				out = append(out, id)
			}
			continue
		}
		a := series[id]
		if a == nil {
			a = &acc{total: total}
			series[id] = a
		}
		if done {
			a.finished++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for id, a := range series {
		if a.total > 0 && a.finished >= a.total {
			out = append(out, id)
		}
	}
	return out, nil
}
