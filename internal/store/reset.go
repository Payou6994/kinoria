package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
)

// Changing source rebuilds the catalog: the IDs of the two sources have nothing in common.
// My List is set aside (TMDb ID, name and year) then reattached to the new titles after the sync.

const pendingSchema = `CREATE TABLE IF NOT EXISTS mylist_pending (
	profile_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
	kind       TEXT    NOT NULL,
	tmdb_id    TEXT    NOT NULL DEFAULT '',
	name       TEXT    NOT NULL,
	year       INTEGER NOT NULL DEFAULT 0,
	added_at   INTEGER NOT NULL,
	pended_at  INTEGER NOT NULL DEFAULT 0, -- date set aside
	PRIMARY KEY (profile_id, kind, tmdb_id, name, year)
)`

// ResetCatalog empties the catalog (titles, streams, My List, channels) after setting My List aside.
func (s *Store) ResetCatalog(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := pendProgress(ctx, tx); err != nil {
		return err
	}
	for _, q := range []string{
		`INSERT OR IGNORE INTO mylist_pending (profile_id, kind, tmdb_id, name, year, added_at, pended_at)
		 SELECT m.profile_id, t.kind, t.tmdb_id, t.name, t.year, m.added_at, unixepoch() FROM mylist m JOIN titles t ON t.id = m.title_id`,
		`DELETE FROM streams`,
		`DELETE FROM titles`,           // playback positions deleted along with them (set aside just before: pendProgress)
		`DELETE FROM episode_measures`, // kept by episode ID, which another provider gives to other episodes
		`DELETE FROM channels`,         // favorites stay: reattached by name after the sync (RelinkFavorites)
		`DELETE FROM programmes`,
		`DELETE FROM settings WHERE key = 'guide_at'`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RelinkMyList reattaches the set-aside entries to the matching titles (same TMDb ID, otherwise same
// name — ignoring accents, case and punctuation — and same year). Entries without a match
// stay pending for a later sync, 30 days at most.
func (s *Store) RelinkMyList(ctx context.Context) (int64, error) {
	type pending struct {
		rowid, profile, year, added int64
		kind, tmdb, name            string
	}
	rows, err := s.db.QueryContext(ctx, `SELECT rowid, profile_id, kind, tmdb_id, name, year, added_at FROM mylist_pending`)
	if err != nil {
		return 0, err
	}
	var todo []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.rowid, &p.profile, &p.kind, &p.tmdb, &p.name, &p.year, &p.added); err != nil {
			rows.Close()
			return 0, err
		}
		todo = append(todo, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var linked int64
	for _, p := range todo {
		id, err := s.matchTitle(ctx, p.kind, p.tmdb, p.name, p.year)
		if err != nil {
			return linked, err
		}
		if id == 0 {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO mylist (profile_id, title_id, added_at) VALUES (?, ?, ?)`, p.profile, id, p.added); err != nil {
			return linked, err
		}
		if _, err := s.db.ExecContext(ctx, `DELETE FROM mylist_pending WHERE rowid = ?`, p.rowid); err != nil {
			return linked, err
		}
		linked++
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM mylist_pending WHERE pended_at < ?`, time.Now().Add(-30*24*time.Hour).Unix())
	return linked, err
}

// matchTitle looks up a title by TMDb ID, otherwise by normalized name and year (0: none).
func (s *Store) matchTitle(ctx context.Context, kind, tmdb, name string, year int64) (int64, error) {
	var id int64
	if tmdb != "" {
		err := s.db.QueryRowContext(ctx, `SELECT id FROM titles WHERE kind = ? AND tmdb_id = ? ORDER BY id LIMIT 1`, kind, tmdb).Scan(&id)
		if err == nil {
			return id, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, name FROM titles WHERE kind = ? AND year = ?`, kind, year)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	want := fold(name)
	for rows.Next() {
		var n string
		if err := rows.Scan(&id, &n); err != nil {
			return 0, err
		}
		if fold(n) == want {
			return id, nil
		}
	}
	return 0, rows.Err()
}

var foldAccents = strings.NewReplacer(
	"à", "a", "â", "a", "ä", "a", "á", "a", "ã", "a", "å", "a", "ç", "c", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"î", "i", "ï", "i", "í", "i", "ì", "i", "ô", "o", "ö", "o", "ó", "o", "ò", "o", "õ", "o", "ù", "u", "û", "u",
	"ü", "u", "ú", "u", "ÿ", "y", "ñ", "n", "œ", "oe", "æ", "ae", "ß", "ss",
)

// fold reduces a name to its letters and digits, lowercase and without accents (same rule as catalog.normalize).
func fold(s string) string {
	s = foldAccents.Replace(strings.ToLower(s))
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Fold reduces a name to its letters and digits, lowercase and without accents (name matching).
func Fold(s string) string { return fold(s) }

// searchFold prepares a name for search: lowercase, without accents, letters and digits separated by a single
// space ("Les Évadés" → "les evades"). Same rule for the search_name column and for the search query.
func searchFold(s string) string {
	s = foldAccents.Replace(strings.ToLower(s))
	var b strings.Builder
	space := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteRune(r)
			space = false
		} else {
			space = true
		}
	}
	return b.String()
}

// fillSearchNames fills search_name for titles that lack it (migration; the sync keeps it up to date).
func fillSearchNames(db *sql.DB) error {
	rows, err := db.Query(`SELECT id, name FROM titles WHERE search_name = '' AND name <> ''`)
	if err != nil {
		return err
	}
	type pair struct {
		id   int64
		name string
	}
	var todo []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.id, &p.name); err != nil {
			rows.Close()
			return err
		}
		todo = append(todo, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(todo) == 0 {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no effect after Commit
	st, err := tx.Prepare(`UPDATE titles SET search_name = ? WHERE id = ?`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, p := range todo {
		if _, err := st.Exec(searchFold(p.name), p.id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
