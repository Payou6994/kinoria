package store

import (
	"database/sql"
	"html"
	"strings"
)

// Genre names (ticket #249): TMDb leaves some series genres untranslated in French (« Action & Adventure », « Kids »,
// « War & Politics »…) and providers send their own (« Drama », « COMEDY »). Every genre is stored under one French
// name, so that a series and a movie of the same genre meet in the same row and the interface can translate it.
var genreNames = map[string]string{
	"action":                    "Action",
	"action & adventure":        "Action & Aventure",
	"adventure":                 "Aventure",
	"animation":                 "Animation",
	"comedy":                    "Comédie",
	"crime":                     "Crime",
	"documentary":               "Documentaire",
	"drama":                     "Drame",
	"family":                    "Familial",
	"fantasy":                   "Fantastique",
	"history":                   "Histoire",
	"horror":                    "Horreur",
	"kids":                      "Enfants",
	"music":                     "Musique",
	"mystery":                   "Mystère",
	"news":                      "Actualités",
	"reality":                   "Téléréalité",
	"romance":                   "Romance",
	"sci-fi & fantasy":          "Science-Fiction & Fantastique",
	"science fiction":           "Science-Fiction",
	"soap":                      "Feuilleton",
	"talk":                      "Talk-show",
	"thriller":                  "Thriller",
	"tv movie":                  "Téléfilm",
	"war":                       "Guerre",
	"war & politics":            "Guerre & Politique",
	"western":                   "Western",
	"policier":                  "Crime",
	"science-fiction & fantasy": "Science-Fiction & Fantastique",
}

// CanonGenres returns a comma-separated genre list under the French names, without duplicates nor bare numbers.
func CanonGenres(s string) string {
	var out []string
	seen := map[string]bool{}
	for _, g := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '/' || r == '|' }) {
		g = strings.TrimSpace(html.UnescapeString(g))
		if g == "" || strings.Trim(g, "0123456789") == "" {
			continue
		}
		if fr, ok := genreNames[strings.ToLower(g)]; ok {
			g = fr
		}
		if !seen[g] {
			seen[g] = true
			out = append(out, g)
		}
	}
	return strings.Join(out, ",")
}

// canonStoredGenres rewrites the stored genre lists once under the French names (migration step of ticket #249);
// titles enriched afterwards go through CanonGenres. Only the lists that change are written.
func canonStoredGenres(db *sql.DB) error {
	rows, err := db.Query(`SELECT id, genres FROM titles WHERE genres <> ''`)
	if err != nil {
		return err
	}
	changed := map[int64]string{}
	for rows.Next() {
		var id int64
		var g string
		if err := rows.Scan(&id, &g); err != nil {
			rows.Close()
			return err
		}
		if c := CanonGenres(g); c != g {
			changed[id] = c
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for id, g := range changed {
		if _, err := tx.Exec(`UPDATE titles SET genres = ? WHERE id = ?`, g, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// genresStep marks the genre rewrite in the migration steps (the rewrite itself is Go code, see canonStoredGenres).
const genresStep = `SELECT 1`
