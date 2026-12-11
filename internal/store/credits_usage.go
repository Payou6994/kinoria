package store

import (
	"context"
	"time"
)

// How episodes are watched around their opening and end credits (ticket #273): the players report what the viewer
// did, and the markers are corrected when several viewings agree (api/credits_usage.go).
const creditsEventsSchema = `
CREATE TABLE IF NOT EXISTS credits_events (
	id          INTEGER PRIMARY KEY,
	stream_uuid TEXT    NOT NULL,
	title_id    INTEGER NOT NULL,
	season      INTEGER NOT NULL,
	profile_id  INTEGER NOT NULL,
	kind        TEXT    NOT NULL,
	at          REAL    NOT NULL,
	target      REAL    NOT NULL DEFAULT -1,
	duration    REAL    NOT NULL DEFAULT 0,
	created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS credits_events_stream ON credits_events (stream_uuid, created_at);
CREATE INDEX IF NOT EXISTS credits_events_season ON credits_events (title_id, season);`

// Kinds of viewer actions reported by the players.
const (
	EventLeave       = "leave"        // the player was closed or another episode started at At
	EventSeek        = "seek"         // the viewer moved from At to Target
	EventSkipIntro   = "skip-intro"   // "Skip intro" pressed at At (Target: where it went)
	EventSkipCredits = "skip-credits" // "Skip credits" / next episode pressed at At
)

// CreditsEvent is one viewer action on an episode.
type CreditsEvent struct {
	UUID      string
	TitleID   int64
	Season    int
	ProfileID int64
	Kind      string
	At        float64 // position, seconds
	Target    float64 // seek target, seconds (-1: none)
	Duration  float64 // the episode's length as the player knows it (0: unknown)
	Created   time.Time
}

// AddCreditsEvent records a viewer action; events older than half a year are dropped along the way.
func (s *Store) AddCreditsEvent(ctx context.Context, e CreditsEvent) error {
	now := time.Now()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO credits_events
(stream_uuid, title_id, season, profile_id, kind, at, target, duration, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.UUID, e.TitleID, e.Season, e.ProfileID, e.Kind, e.At, e.Target, e.Duration, now.Unix()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM credits_events WHERE created_at < ?`, now.AddDate(0, -6, 0).Unix())
	return err
}

// CreditsEvents returns the actions reported on an episode, oldest first.
func (s *Store) CreditsEvents(ctx context.Context, uuid string) ([]CreditsEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT stream_uuid, title_id, season, profile_id, kind, at, target, duration, created_at
FROM credits_events WHERE stream_uuid = ? ORDER BY created_at, id`, uuid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CreditsEvent
	for rows.Next() {
		var e CreditsEvent
		var at int64
		if err := rows.Scan(&e.UUID, &e.TitleID, &e.Season, &e.ProfileID, &e.Kind, &e.At, &e.Target, &e.Duration, &at); err != nil {
			return nil, err
		}
		e.Created = time.Unix(at, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}

// SeasonEpisodesWithEvents returns the episodes of a season some actions were reported on.
func (s *Store) SeasonEpisodesWithEvents(ctx context.Context, titleID int64, season int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT stream_uuid FROM credits_events WHERE title_id = ? AND season = ?`,
		titleID, season)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// SeasonOffsets is a gap found between the learned markers and how a season is watched, applied to its episodes
// nobody watched yet (seconds; 0: none).
type SeasonOffsets struct {
	Intro, Credits float64
}

// SetSeasonOffsets records a season's offsets (kept with what was learned of it, applied by the learning too).
func (s *Store) SetSeasonOffsets(ctx context.Context, titleID int64, season int, o SeasonOffsets) error {
	_, err := s.db.ExecContext(ctx, `UPDATE credits_seasons SET intro_offset = ?, credits_offset = ? WHERE title_id = ? AND season = ?`,
		o.Intro, o.Credits, titleID, season)
	return err
}

// SeasonOffsetsOf returns a season's offsets.
func (s *Store) SeasonOffsetsOf(ctx context.Context, titleID int64, season int) SeasonOffsets {
	var o SeasonOffsets
	_ = s.db.QueryRowContext(ctx, `SELECT intro_offset, credits_offset FROM credits_seasons WHERE title_id = ? AND season = ?`,
		titleID, season).Scan(&o.Intro, &o.Credits)
	return o
}

// LearnedEpisodesOf returns a season's episodes whose markers were learned ahead, with their markers.
func (s *Store) LearnedEpisodesOf(ctx context.Context, titleID int64, season int) (map[string]Markers, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.stream_uuid, m.intro_start, m.intro_end, m.credits_start, m.source
FROM credits_episodes e JOIN episode_markers m ON m.stream_uuid = e.stream_uuid
WHERE e.title_id = ? AND e.season = ?`, titleID, season)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Markers{}
	for rows.Next() {
		var u string
		var m Markers
		if err := rows.Scan(&u, &m.IntroStart, &m.IntroEnd, &m.CreditsStart, &m.Source); err != nil {
			return nil, err
		}
		out[u] = m
	}
	return out, rows.Err()
}

// ReplaceEpisodeMarkers writes an episode's markers as they are (a correction: no ranking).
func (s *Store) ReplaceEpisodeMarkers(ctx context.Context, uuid string, m Markers) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO episode_markers (stream_uuid, intro_start, intro_end, credits_start, source)
VALUES (?, ?, ?, ?, ?)`, uuid, m.IntroStart, m.IntroEnd, m.CreditsStart, m.Source)
	return err
}
