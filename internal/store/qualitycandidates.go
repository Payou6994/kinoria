package store

import (
	"context"
	"strings"
)

// QualityCandidate is a title whose versions are worth checking, with the episode a profile is at (0: none; series).
type QualityCandidate struct {
	TitleID int64
	Kind    string
	Episode int64 // episode id (progress key) of the most recent position
}

// QualityCandidates returns the titles whose versions are worth checking first: films and series with at least two
// publications, or one whose name, category or tags say 4K, UHD, 2160, HDR, Dolby Vision, DV or DOVI (as words where a
// word could hide in another: " DV " but not DVD or ADVENTURE, like catalog.NamedDV). The others have nothing to choose
// between or to verify. A film whose versions are all checked is left out, and so are the titles in skip (series
// found with nothing left to probe). Those being watched come first (most recent first), then those in a list, then
// the latest additions (recent: how many of them).
func (s *Store) QualityCandidates(ctx context.Context, recent, limit int, skip []int64) ([]QualityCandidate, error) {
	skipped := make([]string, len(skip))
	args := make([]any, 0, len(skip)+2)
	for i, id := range skip {
		skipped[i] = "?"
		args = append(args, id)
	}
	notSkipped := ""
	if len(skip) > 0 {
		notSkipped = " AND t.id NOT IN (" + strings.Join(skipped, ",") + ")"
	}
	args = append(args, recent, limit)
	// words: a publication's name, category and tags (comma-separated) upper-cased once, padded with spaces.
	rows, err := s.db.QueryContext(ctx, `
WITH words (title_id, kind, checked, txt) AS (
	SELECT title_id, kind, CASE WHEN json_valid(tech) THEN COALESCE(json_extract(tech, '$.checked'), 0) ELSE 0 END <> 0,
		' ' || REPLACE(UPPER(name || ' ' || category || ' ' || tags), ',', ' ') || ' '
	FROM streams
), elig (id, kind, added_at) AS (
	SELECT t.id, t.kind, t.added_at FROM titles t
	WHERE ((SELECT COUNT(*) FROM words w WHERE w.title_id = t.id) >= 2
	OR EXISTS (SELECT 1 FROM words w WHERE w.title_id = t.id AND (
		w.txt LIKE '%4K%' OR w.txt LIKE '%UHD%' OR w.txt LIKE '%2160%' OR w.txt LIKE '%HDR%'
		OR w.txt LIKE '%DOLBY VISION%' OR w.txt LIKE '% DV %' OR w.txt LIKE '%DOVI%')))
	AND (t.kind <> 'movie' OR EXISTS (SELECT 1 FROM words w WHERE w.title_id = t.id AND w.kind = 'movie' AND NOT w.checked))`+
		notSkipped+ // #nosec G202 -- placeholders only
		`
), c (id, pri, at) AS (
	SELECT p.title_id, 0, MAX(p.updated_at) FROM progress p JOIN elig e ON e.id = p.title_id GROUP BY p.title_id
	UNION ALL
	SELECT m.title_id, 1, MAX(m.added_at) FROM mylist m JOIN elig e ON e.id = m.title_id GROUP BY m.title_id
	UNION ALL
	SELECT id, 2, added_at FROM (SELECT id, added_at FROM elig ORDER BY added_at DESC LIMIT ?)
)
SELECT c.id, e.kind, CASE WHEN e.kind = 'series' THEN COALESCE((SELECT CAST(p.episode_key AS INTEGER) FROM progress p
	WHERE p.title_id = c.id AND p.episode_key <> '' ORDER BY p.updated_at DESC LIMIT 1), 0) ELSE 0 END
FROM c JOIN elig e ON e.id = c.id GROUP BY c.id ORDER BY MIN(c.pri), MAX(c.at) DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QualityCandidate
	for rows.Next() {
		var c QualityCandidate
		if err := rows.Scan(&c.TitleID, &c.Kind, &c.Episode); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
