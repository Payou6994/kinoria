package store

import (
	"context"
	"strings"
)

// Kids profiles (ticket #22): a title is visible if its TMDb rating (minimum age) does not exceed the
// profile's age; without a rating, only if it belongs to a family or children's genre.

// kidsGenres: TMDb genres (French and English) that make a title without a rating visible.
var kidsGenres = []string{"Familial", "Enfants", "Family", "Kids"}

// KidsAllowed reports whether a title suits a kids profile of age maxAge (0: no limit).
func KidsAllowed(t *Title, maxAge int) bool {
	if maxAge <= 0 {
		return true
	}
	if t.CertAge >= 0 {
		return t.CertAge <= maxAge
	}
	for _, g := range strings.Split(t.Genres, ",") {
		for _, k := range kidsGenres {
			if strings.EqualFold(strings.TrimSpace(g), k) {
				return true
			}
		}
	}
	return false
}

// kidsWhere: same rule as KidsAllowed, in SQL ("Browse" pages: correct pagination).
func kidsWhere(maxAge int) (string, []any) {
	conds := make([]string, len(kidsGenres))
	args := []any{maxAge}
	for i, g := range kidsGenres {
		conds[i] = "(',' || genres || ',') LIKE ?"
		args = append(args, "%,"+g+",%")
	}
	return "(cert_age BETWEEN 0 AND ? OR (cert_age < 0 AND (" + strings.Join(conds, " OR ") + ")))", args
}

// CertTarget: title whose rating is still to be read at TMDb.
type CertTarget struct {
	ID     int64
	Kind   string
	TMDBID string
}

// CertPending returns enriched titles whose rating has never been read (background catch-up).
func (s *Store) CertPending(ctx context.Context, limit int) ([]CertTarget, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, tmdb_id FROM titles
WHERE tmdb_id <> '' AND enriched_at > 0 AND cert_at = 0 ORDER BY popularity DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CertTarget{}
	for rows.Next() {
		var c CertTarget
		if err := rows.Scan(&c.ID, &c.Kind, &c.TMDBID); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetCert records the rating of a TMDb title (all its versions; -1: none found).
func (s *Store) SetCert(ctx context.Context, kind, tmdbID string, age int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE titles SET cert_age = ?, cert_at = strftime('%s', 'now') WHERE kind = ? AND tmdb_id = ?`, age, kind, tmdbID)
	return err
}
