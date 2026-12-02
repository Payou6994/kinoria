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

// Names in Latin script (ticket #23): TMDb sometimes gives a person's name in its original script
// (Hindi, Japanese, Korean…). Their profile lists other forms (also_known_as), almost always including a Latin one:
// it is kept, and stored per person in the database so it is only requested once.

// isLatin: all letters of the name are Latin (accents included).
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

// latinize replaces, in a title's cast and directors, non-Latin names with their Latin form.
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
				slog.Warn("tmdb: Latin name", "person", p.ID, "err", err)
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

// latinName reads a person's profile and returns the first of their other forms in Latin script ("" otherwise).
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
