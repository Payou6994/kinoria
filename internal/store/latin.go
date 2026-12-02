package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"
)

// Latin names of TMDb people (ticket #23), requested once per person.

const latinSchema = `
CREATE TABLE IF NOT EXISTS person_latin (
	person_id INTEGER PRIMARY KEY,
	name      TEXT NOT NULL
);`

// LatinName returns the Latin name kept for a person; known false if it was never requested ("": none).
func (s *Store) LatinName(ctx context.Context, id int64) (name string, known bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT name FROM person_latin WHERE person_id = ?`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return name, err == nil, err
}

// SetLatinName keeps a person's Latin name ("": none found, so as not to ask again).
func (s *Store) SetLatinName(ctx context.Context, id int64, name string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO person_latin (person_id, name) VALUES (?, ?)
		ON CONFLICT (person_id) DO UPDATE SET name = excluded.name`, id, name)
	return err
}

// nonLatin: the text contains a letter from a non-Latin script.
func nonLatin(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) {
			return true
		}
	}
	return false
}

// reenrichNonLatin sends back through TMDb enrichment, once, the records whose cast or
// directors contain non-Latin names (introduction of Latin names).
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
		q := `UPDATE titles SET enriched_at = 0 WHERE id IN (?` + strings.Repeat(",?", len(chunk)-1) + `)` // #nosec G202 -- only "?" placeholders, values are passed as parameters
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
