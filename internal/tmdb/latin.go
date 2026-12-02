package tmdb

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"kinoria/internal/store"
)

// Noms en caractères latins (ticket #23) : TMDb donne parfois le nom d'une personne dans son écriture d'origine
// (hindi, japonais, coréen…). Sa fiche en liste d'autres formes (also_known_as), dont presque toujours une latine :
// elle est retenue, et gardée en base par personne pour ne la demander qu'une fois.

// isLatin : toutes les lettres du nom sont latines (accents compris).
func isLatin(s string) bool {
	letters := false
	for _, r := range s {
		if unicode.IsLetter(r) {
			if !unicode.Is(unicode.Latin, r) {
				return false
			}
			letters = true
		}
	}
	return letters
}

func personNames(ps []store.Person) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Name
	}
	return out
}

// latinize remplace, dans la distribution et la réalisation d'une fiche, les noms non latins par leur forme latine.
func (c *Client) latinize(ctx context.Context, st *store.Store, e *store.Enrichment) {
	repl := map[string]string{}
	for _, p := range e.People {
		if p.ID == 0 || isLatin(p.Name) {
			continue
		}
		latin, known, err := st.LatinName(ctx, p.ID)
		if err != nil {
			return
		}
		if !known {
			latin = c.latinName(ctx, p.ID)
			if ctx.Err() != nil {
				return
			}
			if err := st.SetLatinName(ctx, p.ID, latin); err != nil {
				slog.Warn("tmdb : nom latin", "personne", p.ID, "err", err)
			}
		}
		if latin != "" {
			repl[p.Name] = latin
		}
	}
	for i, n := range e.Cast {
		if l, ok := repl[n]; ok {
			e.Cast[i] = l
		}
	}
	for i, n := range e.Directors {
		if l, ok := repl[n]; ok {
			e.Directors[i] = l
		}
	}
}

// latinName lit la fiche d'une personne et rend la première de ses autres formes en caractères latins ("" sinon).
func (c *Client) latinName(ctx context.Context, id int64) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+"/person/"+strconv.FormatInt(id, 10), nil)
	if err != nil {
		return ""
	}
	c.authorize(req, url.Values{})
	resp, err := c.do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return ""
	}
	var p struct {
		AKA []string `json:"also_known_as"`
	}
	if json.NewDecoder(resp.Body).Decode(&p) != nil {
		return ""
	}
	for _, n := range p.AKA {
		if n = strings.TrimSpace(n); isLatin(n) {
			return n
		}
	}
	return ""
}
