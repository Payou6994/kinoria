package api

import (
	"net/http"
	"regexp"
	"slices"
	"strconv"

	"kinoria/internal/catalog"
	"kinoria/internal/store"
)

// browsePage : nombre de titres par page de la grille « Parcourir ».
const browsePage = 60

var langCode = regexp.MustCompile(`^[a-z]{2,3}$`)

// browse : GET /api/browse?kind=movie|series&genre=&lang=&decade=&quality=&sort=added|popular|rating|year|name&offset=
// Grille filtrée des pages Films et Séries, par pages de browsePage titres.
func (s *Server) browse(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.Filter{Kind: q.Get("kind"), Genre: q.Get("genre"), Lang: q.Get("lang")}
	if f.Kind != "movie" && f.Kind != "series" {
		http.Error(w, "kind=movie|series requis", http.StatusBadRequest)
		return
	}
	if f.Lang != "" && !langCode.MatchString(f.Lang) {
		http.Error(w, "langue invalide", http.StatusBadRequest)
		return
	}
	if d, err := strconv.Atoi(q.Get("decade")); err == nil && d >= 1900 && d <= 2100 && d%10 == 0 {
		f.MinYear, f.MaxYear = d, d+9
	}
	if v := q.Get("quality"); slices.Contains(catalog.Qualities, v) {
		f.Quality = v
	}
	sort := q.Get("sort")
	switch sort {
	case "added", "popular", "rating", "year", "name":
	default:
		sort = "added"
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	offset = max(offset, 0)
	v := s.viewer(r)
	f.MaxAge = v.maxAge // profil enfant : filtré en base, pour que la pagination reste juste
	items, total, err := s.st.Page(r.Context(), f, sort, browsePage, offset)
	if err != nil {
		fail(w, err)
		return
	}
	next := offset + len(items)
	items = v.filter(items) // compte restreint : page filtrée (total approché)
	light(items)
	s.markNew(r.Context(), items)
	writeJSON(w, map[string]any{"items": items, "total": total, "next": next})
}

// facets : GET /api/facets?kind=&genre= — langues d'origine, décennies et qualités disponibles, pour les filtres.
func (s *Server) facets(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if kind != "movie" && kind != "series" {
		http.Error(w, "kind=movie|series requis", http.StatusBadRequest)
		return
	}
	genre := r.URL.Query().Get("genre")
	v, err := s.memo("facets|"+kind+"|"+genre, func() (any, error) {
		langs, decades, quality, err := s.st.Facets(r.Context(), kind, genre, catalog.Qualities)
		return map[string]any{"languages": langs, "decades": decades, "qualities": quality}, err
	})
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, v)
}
