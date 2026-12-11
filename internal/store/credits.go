package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Opening and end credits learned ahead (ticket #268): per season, what was learned from its first two episodes
// and is then looked for in the others (the opening and end credits' music, or the chapter that ends the opening
// credits), and the episodes already learned, so that a season is not learned twice.
const creditsSchema = `
CREATE TABLE IF NOT EXISTS credits_seasons (
	title_id      INTEGER NOT NULL,
	season        INTEGER NOT NULL,
	intro         BLOB    NOT NULL,
	credits       BLOB    NOT NULL,
	intro_chapter INTEGER NOT NULL DEFAULT -1,
	intro_len     REAL    NOT NULL DEFAULT 0,
	chaptered     INTEGER NOT NULL DEFAULT 0,
	learned_at    INTEGER NOT NULL,
	PRIMARY KEY (title_id, season)
);
CREATE TABLE IF NOT EXISTS credits_episodes (
	stream_uuid TEXT    PRIMARY KEY,
	title_id    INTEGER NOT NULL,
	season      INTEGER NOT NULL,
	learned_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS credits_episodes_title ON credits_episodes (title_id, season);`

// CreditsSeason is what was learned of a season's credits from two of its episodes.
type CreditsSeason struct {
	TitleID int64
	Season  int
	// Intro and Credits: fingerprints of the opening credits and of the end credits (from their start to the end of
	// the file), as heard in the first episode learned; empty when not found.
	Intro, Credits []uint32
	// Chaptered: the files' chapters follow the season's structure (they line up with the opening credits heard);
	// IntroChapter is then the index of the chapter that starts when the opening credits end, IntroLen their length.
	Chaptered    bool
	IntroChapter int
	IntroLen     float64
	// Pictures: the season's end credits have no shared music, they were read from the picture alone (pages of
	// credits up to the end of the file); the other episodes are read the same way.
	Pictures  bool
	LearnedAt time.Time
}

// CreditsSeason returns what was learned of a season (nil: not learned yet).
func (s *Store) CreditsSeason(ctx context.Context, titleID int64, season int) (*CreditsSeason, error) {
	c := CreditsSeason{TitleID: titleID, Season: season}
	var intro, credits []byte
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT intro, credits, intro_chapter, intro_len, chaptered, pictures, learned_at
FROM credits_seasons WHERE title_id = ? AND season = ?`, titleID, season).
		Scan(&intro, &credits, &c.IntroChapter, &c.IntroLen, &c.Chaptered, &c.Pictures, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c.Intro, c.Credits, c.LearnedAt = unpackFingerprint(intro), unpackFingerprint(credits), time.Unix(at, 0)
	return &c, nil
}

// SaveCreditsSeason records what was learned of a season.
func (s *Store) SaveCreditsSeason(ctx context.Context, c CreditsSeason) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO credits_seasons
(title_id, season, intro, credits, intro_chapter, intro_len, chaptered, pictures, learned_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.TitleID, c.Season, packFingerprint(c.Intro), packFingerprint(c.Credits), c.IntroChapter, c.IntroLen, c.Chaptered,
		c.Pictures, time.Now().Unix())
	return err
}

// MarkEpisodeLearned records that an episode's credits were looked for (found or not), with what was learned (the
// end of its opening credits and the start of its end credits, -1: not found), to measure later how far how it is
// watched is from it (ticket #273).
func (s *Store) MarkEpisodeLearned(ctx context.Context, uuid string, titleID int64, season int, introEnd, credits float64) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO credits_episodes
(stream_uuid, title_id, season, learned_at, learned_intro, learned_credits) VALUES (?, ?, ?, ?, ?, ?)`,
		uuid, titleID, season, time.Now().Unix(), introEnd, credits)
	return err
}

// LearnedValues is what was learned ahead of an episode: the end of its opening credits and the start of its end
// credits (-1: not found).
type LearnedValues struct {
	IntroEnd, Credits float64
}

// LearnedValuesOf returns what was learned of each episode of a season.
func (s *Store) LearnedValuesOf(ctx context.Context, titleID int64, season int) (map[string]LearnedValues, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT stream_uuid, learned_intro, learned_credits FROM credits_episodes
WHERE title_id = ? AND season = ?`, titleID, season)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]LearnedValues{}
	for rows.Next() {
		var u string
		var v LearnedValues
		if err := rows.Scan(&u, &v.IntroEnd, &v.Credits); err != nil {
			return nil, err
		}
		out[u] = v
	}
	return out, rows.Err()
}

// LearnedEpisodes returns the episodes of a series whose credits were already looked for.
func (s *Store) LearnedEpisodes(ctx context.Context, titleID int64) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT stream_uuid FROM credits_episodes WHERE title_id = ?`, titleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out[u] = true
	}
	return out, rows.Err()
}

// ForgetCredits forgets what was learned of a series: it is learned again later. The markers stay until replaced.
func (s *Store) ForgetCredits(ctx context.Context, titleID int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM credits_seasons WHERE title_id = ?`, titleID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM credits_episodes WHERE title_id = ?`, titleID)
	return err
}

// CreditsCandidate is a series worth learning, with the episode a profile is at (0: none).
type CreditsCandidate struct {
	TitleID int64
	Episode int64 // episode id (progress key) of the most recent position, to learn its season first
}

// CreditsCandidates returns the series whose credits are worth learning first: those being watched (most recent
// first), then those in a list, then the latest additions (recent: how many of them).
func (s *Store) CreditsCandidates(ctx context.Context, recent, limit int) ([]CreditsCandidate, error) {
	rows, err := s.db.QueryContext(ctx, `
WITH c (id, pri, at) AS (
	SELECT p.title_id, 0, MAX(p.updated_at) FROM progress p JOIN titles t ON t.id = p.title_id AND t.kind = 'series'
	GROUP BY p.title_id
	UNION ALL
	SELECT m.title_id, 1, MAX(m.added_at) FROM mylist m JOIN titles t ON t.id = m.title_id AND t.kind = 'series'
	GROUP BY m.title_id
	UNION ALL
	SELECT id, 2, added_at FROM (SELECT id, added_at FROM titles WHERE kind = 'series' ORDER BY added_at DESC LIMIT ?)
)
SELECT c.id, COALESCE((SELECT CAST(p.episode_key AS INTEGER) FROM progress p WHERE p.title_id = c.id AND p.episode_key <> ''
	ORDER BY p.updated_at DESC LIMIT 1), 0)
FROM c GROUP BY c.id ORDER BY MIN(c.pri), MAX(c.at) DESC LIMIT ?`, recent, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CreditsCandidate
	for rows.Next() {
		var c CreditsCandidate
		if err := rows.Scan(&c.TitleID, &c.Episode); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// LearnedSeason sums up what was learned of a season (administration).
type LearnedSeason struct {
	TitleID   int64     `json:"id"`
	Name      string    `json:"name"`
	Season    int       `json:"season"`
	Chaptered bool      `json:"chaptered"`
	Episodes  int       `json:"episodes"` // episodes looked at
	Intro     int       `json:"intro"`    // of which with their opening credits found
	Credits   int       `json:"credits"`  // with their end credits found
	LearnedAt time.Time `json:"learnedAt"`
}

// LearnedSeasons returns the seasons learned, the latest first.
func (s *Store) LearnedSeasons(ctx context.Context, limit int) ([]LearnedSeason, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT cs.title_id, t.name, cs.season, cs.chaptered,
	COUNT(ce.stream_uuid), COUNT(CASE WHEN em.intro_start >= 0 THEN 1 END), COUNT(CASE WHEN em.credits_start >= 0 THEN 1 END),
	MAX(cs.learned_at, COALESCE(MAX(ce.learned_at), 0))
FROM credits_seasons cs
JOIN titles t ON t.id = cs.title_id
LEFT JOIN credits_episodes ce ON ce.title_id = cs.title_id AND ce.season = cs.season
LEFT JOIN episode_markers em ON em.stream_uuid = ce.stream_uuid
GROUP BY cs.title_id, cs.season
ORDER BY 8 DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LearnedSeason
	for rows.Next() {
		var l LearnedSeason
		var at int64
		if err := rows.Scan(&l.TitleID, &l.Name, &l.Season, &l.Chaptered, &l.Episodes, &l.Intro, &l.Credits, &at); err != nil {
			return nil, err
		}
		l.LearnedAt = time.Unix(at, 0)
		out = append(out, l)
	}
	return out, rows.Err()
}
