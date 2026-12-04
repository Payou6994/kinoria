package store

import (
	"context"
	"strings"
)

// QualityFunc deduces the qualities of a publication (name, category, technical sheet JSON): see catalog.StreamQuality.
type QualityFunc func(name, category, tech string) []string

// RefreshQuality recomputes the quality column ("4k,dv,hdr,atmos"): union of the qualities of a title's publications
// and of its technical sheet. titleID is 0 for the whole catalog (after a sync, at startup).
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
	rows, err := s.db.QueryContext(ctx, `SELECT title_id, name, category, tech FROM streams`+where, args...) // #nosec G202 -- fixed clause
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
	// Sheet of the title itself (single-publication titles: the sheet is only saved there).
	twhere := " WHERE tech <> ''"
	if titleID > 0 {
		twhere += " AND id = ?"
	}
	rows, err = s.db.QueryContext(ctx, `SELECT id, tech FROM titles`+twhere, args...) // #nosec G202 -- fixed clause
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

	// Full refresh: titles that lost every quality are cleared one by one. Clearing them all first rewrote every
	// title twice after each sync (ticket #158); only real changes are written now.
	var cleared []int64
	if titleID == 0 {
		rows, err := s.db.QueryContext(ctx, `SELECT id FROM titles WHERE quality <> ''`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			if len(found[id]) == 0 {
				cleared = append(cleared, id)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no effect after Commit
	for _, id := range cleared {
		if _, err := tx.ExecContext(ctx, `UPDATE titles SET quality = '' WHERE id = ?`, id); err != nil {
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
