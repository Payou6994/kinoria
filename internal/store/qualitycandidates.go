package store

import "context"

// QualityCandidate is a title whose versions are worth checking, with the episode a profile is at (0: none; series).
type QualityCandidate struct {
	TitleID int64
	Kind    string
	Episode int64 // episode id (progress key) of the most recent position
}

// QualityCandidates returns the titles whose versions are worth checking first: films and series with at least two
// publications, or one whose name, category or tags say 4K, UHD, 2160, HDR, Dolby Vision, DV or DOVI (the others have
// nothing to choose between or to verify). Those being watched come first (most recent first), then those in a list,
// then the latest additions (recent: how many of them).
func (s *Store) QualityCandidates(ctx context.Context, recent, limit int) ([]QualityCandidate, error) {
	rows, err := s.db.QueryContext(ctx, `
WITH elig (id, kind, added_at) AS (
	SELECT t.id, t.kind, t.added_at FROM titles t
	WHERE (SELECT COUNT(*) FROM streams s WHERE s.title_id = t.id) >= 2
	OR EXISTS (SELECT 1 FROM streams s WHERE s.title_id = t.id AND (
		UPPER(s.name || ' ' || s.category || ' ' || s.tags) LIKE '%4K%'
		OR UPPER(s.name || ' ' || s.category || ' ' || s.tags) LIKE '%UHD%'
		OR UPPER(s.name || ' ' || s.category || ' ' || s.tags) LIKE '%2160%'
		OR UPPER(s.name || ' ' || s.category || ' ' || s.tags) LIKE '%HDR%'
		OR UPPER(s.name || ' ' || s.category || ' ' || s.tags) LIKE '%DOLBY VISION%'
		OR UPPER(s.name || ' ' || s.category || ' ' || s.tags) LIKE '%DV%'
		OR UPPER(s.name || ' ' || s.category || ' ' || s.tags) LIKE '%DOVI%'))
), c (id, pri, at) AS (
	SELECT p.title_id, 0, MAX(p.updated_at) FROM progress p JOIN elig e ON e.id = p.title_id GROUP BY p.title_id
	UNION ALL
	SELECT m.title_id, 1, MAX(m.added_at) FROM mylist m JOIN elig e ON e.id = m.title_id GROUP BY m.title_id
	UNION ALL
	SELECT id, 2, added_at FROM (SELECT id, added_at FROM elig ORDER BY added_at DESC LIMIT ?)
)
SELECT c.id, e.kind, CASE WHEN e.kind = 'series' THEN COALESCE((SELECT CAST(p.episode_key AS INTEGER) FROM progress p
	WHERE p.title_id = c.id AND p.episode_key <> '' ORDER BY p.updated_at DESC LIMIT 1), 0) ELSE 0 END
FROM c JOIN elig e ON e.id = c.id GROUP BY c.id ORDER BY MIN(c.pri), MAX(c.at) DESC LIMIT ?`, recent, limit)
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
