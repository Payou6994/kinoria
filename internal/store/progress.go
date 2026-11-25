package store

import (
	"context"
	"time"
)

// Progress est la position de lecture d'un profil dans un film, ou dans un épisode d'une série (Episode = id de
// l'épisode chez la source).
type Progress struct {
	TitleID   int64  `json:"titleId"`
	Episode   string `json:"episode,omitempty"`
	Position  int    `json:"position"` // secondes
	Duration  int    `json:"duration"` // secondes (0 si inconnue)
	Finished  bool   `json:"finished"`
	UpdatedAt int64  `json:"updatedAt"` // millisecondes
}

// MinResume : en dessous de cette position (secondes), on considère que la lecture n'a pas vraiment commencé.
const MinResume = 30

// Finished indique qu'un film ou un épisode a été vu jusqu'au générique : il reste moins de 5 % de la durée,
// et au moins 90 secondes sont tolérées pour les épisodes courts.
func Finished(position, duration int) bool {
	if duration <= 0 {
		return false
	}
	rest := max(90, duration/20)
	return duration-position <= rest
}

// SaveProgress enregistre la position de lecture d'un profil. Une position proche du début n'efface pas une position
// plus avancée (lecture relancée puis quittée aussitôt), sauf si le titre était fini : on le revoit alors du début.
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

// TitleProgress renvoie les positions d'un profil dans un titre, la plus récente d'abord.
func (s *Store) TitleProgress(ctx context.Context, profile, title int64) ([]Progress, error) {
	return s.progress(ctx, `SELECT title_id, episode_key, position_s, duration_s, updated_at FROM progress
		WHERE profile_id = ? AND title_id = ? ORDER BY updated_at DESC`, profile, title)
}

// LatestProgress renvoie, pour chaque titre commencé par le profil, sa position la plus récente (le dernier épisode
// regardé pour une série), du plus récent au plus ancien.
func (s *Store) LatestProgress(ctx context.Context, profile int64, limit int) ([]Progress, error) {
	return s.progress(ctx, `SELECT title_id, episode_key, position_s, duration_s, updated_at FROM (
			SELECT *, row_number() OVER (PARTITION BY title_id ORDER BY updated_at DESC, rowid DESC) AS n
			FROM progress WHERE profile_id = ?
		) WHERE n = 1 ORDER BY updated_at DESC LIMIT ?`, profile, limit)
}

// DeleteProgress oublie la progression d'un profil dans un titre (retrait de « Reprendre »).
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
