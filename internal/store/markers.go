package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"time"
)

// Opening and end credits of episodes: the audio fingerprint heard while an episode played
// (play.EpisodeAudio), kept to be compared with the next episodes of the series, and the markers found, per file
// (stream id at the source: each version of an episode has its own timings).
const markersSchema = `
CREATE TABLE IF NOT EXISTS episode_audio (
	stream_uuid TEXT    PRIMARY KEY,
	title_id    INTEGER NOT NULL,
	head        BLOB    NOT NULL,
	tail        BLOB    NOT NULL,
	tail_start  REAL    NOT NULL,
	heard_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS episode_audio_title ON episode_audio (title_id, heard_at);
CREATE TABLE IF NOT EXISTS episode_markers (
	stream_uuid   TEXT PRIMARY KEY,
	intro_start   REAL NOT NULL DEFAULT -1,
	intro_end     REAL NOT NULL DEFAULT -1,
	credits_start REAL NOT NULL DEFAULT -1,
	source        TEXT NOT NULL DEFAULT ''
);`

// HeardEpisode is the stored fingerprint of an episode.
type HeardEpisode struct {
	UUID      string
	Head      []uint32
	Tail      []uint32 // empty when the end was not heard
	TailStart float64
}

// Markers of an episode's file, in seconds; negative: unknown.
type Markers struct {
	IntroStart, IntroEnd, CreditsStart float64
	Source                             string // MarkersWatched, "chapters", MarkersLearned or "audio"
}

// MarkersWatched: markers corrected by how the episode was watched (several viewings agreeing, ticket #273); they
// come before every other source.
const MarkersWatched = "watched"

// MarkersLearned: markers learned ahead, before the episode was watched, from its own file (chapters that follow the
// series' structure, or its audio and picture matched with the season's).
const MarkersLearned = "learned"

// NoMarkers: nothing known.
var NoMarkers = Markers{IntroStart: -1, IntroEnd: -1, CreditsStart: -1}

func packFingerprint(v []uint32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[4*i:], x)
	}
	return b
}

func unpackFingerprint(b []byte) []uint32 {
	v := make([]uint32, len(b)/4)
	for i := range v {
		v[i] = binary.LittleEndian.Uint32(b[4*i:])
	}
	return v
}

// SaveHeardEpisode keeps an episode's fingerprint; an end already heard is kept when this playback did not reach it.
func (s *Store) SaveHeardEpisode(ctx context.Context, titleID int64, h HeardEpisode) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO episode_audio (stream_uuid, title_id, head, tail, tail_start, heard_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (stream_uuid) DO UPDATE SET title_id = excluded.title_id, heard_at = excluded.heard_at,
	head = CASE WHEN length(excluded.head) >= length(episode_audio.head) THEN excluded.head ELSE episode_audio.head END,
	tail = CASE WHEN length(excluded.tail) > 0 THEN excluded.tail ELSE episode_audio.tail END,
	tail_start = CASE WHEN length(excluded.tail) > 0 THEN excluded.tail_start ELSE episode_audio.tail_start END`,
		h.UUID, titleID, packFingerprint(h.Head), packFingerprint(h.Tail), h.TailStart, time.Now().Unix())
	return err
}

// HeardEpisodes returns the fingerprints of a series' other episodes, most recently heard first.
func (s *Store) HeardEpisodes(ctx context.Context, titleID int64, except string, limit int) ([]HeardEpisode, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT stream_uuid, head, tail, tail_start FROM episode_audio
WHERE title_id = ? AND stream_uuid <> ? ORDER BY heard_at DESC LIMIT ?`, titleID, except, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HeardEpisode
	for rows.Next() {
		var h HeardEpisode
		var head, tail []byte
		if err := rows.Scan(&h.UUID, &head, &tail, &h.TailStart); err != nil {
			return nil, err
		}
		h.Head, h.Tail = unpackFingerprint(head), unpackFingerprint(tail)
		out = append(out, h)
	}
	return out, rows.Err()
}

// EpisodeMarkers returns the markers of an episode's file (NoMarkers if none).
func (s *Store) EpisodeMarkers(ctx context.Context, uuid string) (Markers, error) {
	m := NoMarkers
	err := s.db.QueryRowContext(ctx, `SELECT intro_start, intro_end, credits_start, source FROM episode_markers WHERE stream_uuid = ?`, uuid).
		Scan(&m.IntroStart, &m.IntroEnd, &m.CreditsStart, &m.Source)
	if errors.Is(err, sql.ErrNoRows) {
		return NoMarkers, nil
	}
	return m, err
}

// SetEpisodeMarkers records the markers found; a negative value leaves the stored one as is. A marker only replaces
// one from a source at least as sure: the file's chapters and what was learned ahead (audio and picture of the
// episode itself), then the audio heard while it played (the end credits' music alone may start after the
// episode's own credits).
func (s *Store) SetEpisodeMarkers(ctx context.Context, uuid string, m Markers) error {
	// ?6: the new marker's rank (markersRank); the stored one's is computed the same way in SQL.
	_, err := s.db.ExecContext(ctx, `INSERT INTO episode_markers (stream_uuid, intro_start, intro_end, credits_start, source)
VALUES (?1, ?2, ?3, ?4, ?5)
ON CONFLICT (stream_uuid) DO UPDATE SET
	intro_start = CASE WHEN excluded.intro_start >= 0 AND (episode_markers.intro_start < 0 OR
		?6 >= CASE episode_markers.source WHEN 'watched' THEN 3 WHEN 'chapters' THEN 2 WHEN 'learned' THEN 2 WHEN 'audio' THEN 1 ELSE 0 END) THEN excluded.intro_start ELSE episode_markers.intro_start END,
	intro_end = CASE WHEN excluded.intro_start >= 0 AND (episode_markers.intro_start < 0 OR
		?6 >= CASE episode_markers.source WHEN 'watched' THEN 3 WHEN 'chapters' THEN 2 WHEN 'learned' THEN 2 WHEN 'audio' THEN 1 ELSE 0 END) THEN excluded.intro_end ELSE episode_markers.intro_end END,
	credits_start = CASE WHEN excluded.credits_start >= 0 AND (episode_markers.credits_start < 0 OR
		?6 >= CASE episode_markers.source WHEN 'watched' THEN 3 WHEN 'chapters' THEN 2 WHEN 'learned' THEN 2 WHEN 'audio' THEN 1 ELSE 0 END) THEN excluded.credits_start ELSE episode_markers.credits_start END,
	source = CASE WHEN ?6 >= CASE episode_markers.source WHEN 'watched' THEN 3 WHEN 'chapters' THEN 2 WHEN 'learned' THEN 2 WHEN 'audio' THEN 1 ELSE 0 END THEN excluded.source ELSE episode_markers.source END`,
		uuid, m.IntroStart, m.IntroEnd, m.CreditsStart, m.Source, markersRank(m.Source))
	return err
}

// markersRank: how sure a marker's source is (see SetEpisodeMarkers).
func markersRank(source string) int {
	switch source {
	case MarkersWatched:
		return 3
	case "chapters", MarkersLearned:
		return 2
	case "audio":
		return 1
	}
	return 0
}
