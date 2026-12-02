package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
)

// Changer de source reconstruit le catalogue : les identifiants des deux sources n'ont rien en commun.
// Ma liste est mise de côté (identifiant TMDb, nom et année) puis rattachée aux nouveaux titres après la synchro.

const pendingSchema = `CREATE TABLE IF NOT EXISTS mylist_pending (
	profile_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
	kind       TEXT    NOT NULL,
	tmdb_id    TEXT    NOT NULL DEFAULT '',
	name       TEXT    NOT NULL,
	year       INTEGER NOT NULL DEFAULT 0,
	added_at   INTEGER NOT NULL,
	pended_at  INTEGER NOT NULL DEFAULT 0, -- date de mise de côté
	PRIMARY KEY (profile_id, kind, tmdb_id, name, year)
)`

// ResetCatalog vide le catalogue (titres, flux, Ma liste, chaînes) après avoir mis Ma liste de côté.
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
		`DELETE FROM titles`,   // positions de lecture supprimées avec (mises de côté juste avant : pendProgress)
		`DELETE FROM channels`, // les favoris restent : rattachés par nom après la synchro (RelinkFavorites)
		`DELETE FROM programmes`,
		`DELETE FROM settings WHERE key = 'guide_at'`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RelinkMyList rattache les entrées mises de côté aux titres qui leur correspondent (même identifiant TMDb, sinon même
// nom — sans tenir compte des accents, de la casse ni de la ponctuation — et même année). Les entrées sans correspondance
// restent en attente pour une prochaine synchro, 30 jours au plus.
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

// matchTitle cherche un titre par identifiant TMDb, sinon par nom normalisé et année (0 : aucun).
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

// fold réduit un nom à ses lettres et chiffres, en minuscules et sans accents (même règle que catalog.normalize).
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

// Fold réduit un nom à ses lettres et chiffres, en minuscules et sans accents (rapprochement de noms).
func Fold(s string) string { return fold(s) }

// searchFold prépare un nom pour la recherche : minuscules, sans accents, lettres et chiffres séparés par une seule
// espace (« Les Évadés » → « les evades »). Même règle pour la colonne search_name et pour ce que l'on cherche.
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

// fillSearchNames remplit search_name pour les titres qui ne l'ont pas (migration ; la synchro le tient à jour).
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
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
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
