package store

import (
	"context"
	"strings"
)

// QualityFunc déduit les qualités d'une publication (nom, catégorie, fiche technique JSON) : voir catalog.StreamQuality.
type QualityFunc func(name, category, tech string) []string

// RefreshQuality recalcule la colonne quality (« 4k,dv,hdr,atmos ») : union des qualités des publications d'un titre
// et de sa fiche technique. titleID vaut 0 pour tout le catalogue (après une sync, au démarrage).
func (s *Store) RefreshQuality(ctx context.Context, titleID int64, fn QualityFunc) error {
	where, args := "", []any{}
	if titleID > 0 {
		where, args = " WHERE title_id = ?", []any{titleID}
	}
	found := map[int64]map[string]bool{}
	add := func(id int64, qs []string) {
		if found[id] == nil {
			found[id] = map[string]bool{}
		}
		for _, q := range qs {
			found[id][q] = true
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT title_id, name, category, tech FROM streams`+where, args...) // #nosec G202 -- clause fixe
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var name, cat, tech string
		if err := rows.Scan(&id, &name, &cat, &tech); err != nil {
			rows.Close()
			return err
		}
		add(id, fn(name, cat, tech))
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// Fiche du titre lui-même (titres à une seule publication : la fiche n'est enregistrée que là).
	twhere := " WHERE tech <> ''"
	if titleID > 0 {
		twhere += " AND id = ?"
	}
	rows, err = s.db.QueryContext(ctx, `SELECT id, tech FROM titles`+twhere, args...) // #nosec G202 -- clause fixe
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var tech string
		if err := rows.Scan(&id, &tech); err != nil {
			rows.Close()
			return err
		}
		add(id, fn("", "", tech))
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	if titleID == 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE titles SET quality = '' WHERE quality <> ''`); err != nil {
			return err
		}
	}
	st, err := tx.PrepareContext(ctx, `UPDATE titles SET quality = ? WHERE id = ? AND quality <> ?`)
	if err != nil {
		return err
	}
	defer st.Close()
	order := []string{"4k", "dv", "hdr", "atmos"}
	for id, set := range found {
		var qs []string
		for _, q := range order {
			if set[q] {
				qs = append(qs, q)
			}
		}
		v := strings.Join(qs, ",")
		if _, err := st.ExecContext(ctx, v, id, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}
