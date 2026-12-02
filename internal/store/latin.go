package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"
)

// Noms latins des personnes TMDb (ticket #23), demandés une fois par personne.

const latinSchema = `
CREATE TABLE IF NOT EXISTS person_latin (
	person_id INTEGER PRIMARY KEY,
	name      TEXT NOT NULL
);`

// LatinName renvoie le nom latin retenu pour une personne ; known faux si elle n'a jamais été demandée ("" : aucun).
func (s *Store) LatinName(ctx context.Context, id int64) (name string, known bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT name FROM person_latin WHERE person_id = ?`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return name, err == nil, err
}

// SetLatinName garde le nom latin d'une personne ("" : aucun trouvé, pour ne pas redemander).
func (s *Store) SetLatinName(ctx context.Context, id int64, name string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO person_latin (person_id, name) VALUES (?, ?)
		ON CONFLICT (person_id) DO UPDATE SET name = excluded.name`, id, name)
	return err
}

// nonLatin : le texte contient une lettre d'une autre écriture que latine.
func nonLatin(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) {
			return true
		}
	}
	return false
}

// reenrichNonLatin fait repasser par l'enrichissement TMDb, une fois, les fiches dont la distribution ou la
// réalisation contient des noms non latins (mise en place des noms latins).
func reenrichNonLatin(db *sql.DB) error {
	rows, err := db.Query(`SELECT id, cast_names || ' ' || directors FROM titles WHERE enriched_at > 0`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		var people string
		if err := rows.Scan(&id, &people); err != nil {
			rows.Close()
			return err
		}
		if nonLatin(people) {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		q := `UPDATE titles SET enriched_at = 0 WHERE id IN (?` + strings.Repeat(",?", len(chunk)-1) + `)` // #nosec G202 -- seulement des « ? », les valeurs passent en paramètres
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		if _, err := db.Exec(q, args...); err != nil {
			return err
		}
	}
	return nil
}
