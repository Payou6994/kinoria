package store

import (
	"context"
	"strings"
)

// Profils enfants (ticket #22) : un titre est visible si sa classification TMDb (âge minimal) ne dépasse pas l'âge
// du profil ; sans classification, seulement s'il est rangé dans un genre familial ou jeunesse.

// kidsGenres : genres TMDb (français et anglais) qui rendent visible un titre sans classification.
var kidsGenres = []string{"Familial", "Enfants", "Family", "Kids"}

// KidsAllowed indique si un titre convient à un profil enfant d'âge maxAge (0 : pas de limite).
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

// kidsWhere : même règle que KidsAllowed, en SQL (pages « Parcourir » : pagination juste).
func kidsWhere(maxAge int) (string, []any) {
	conds := make([]string, len(kidsGenres))
	args := []any{maxAge}
	for i, g := range kidsGenres {
		conds[i] = "(',' || genres || ',') LIKE ?"
		args = append(args, "%,"+g+",%")
	}
	return "(cert_age BETWEEN 0 AND ? OR (cert_age < 0 AND (" + strings.Join(conds, " OR ") + ")))", args
}

// CertTarget : titre dont la classification reste à lire chez TMDb.
type CertTarget struct {
	ID     int64
	Kind   string
	TMDBID string
}

// CertPending renvoie des titres enrichis dont la classification n'a jamais été lue (rattrapage en arrière-plan).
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

// SetCert enregistre la classification d'un titre TMDb (toutes ses versions ; -1 : aucune trouvée).
func (s *Store) SetCert(ctx context.Context, kind, tmdbID string, age int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE titles SET cert_age = ?, cert_at = strftime('%s', 'now') WHERE kind = ? AND tmdb_id = ?`, age, kind, tmdbID)
	return err
}
