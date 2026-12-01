package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPageAndFacets(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	in := []Title{
		{Kind: "movie", SourceID: 1, Name: "Amélie", Year: 2001, Poster: "p", Genres: "Comédie"},
		{Kind: "movie", SourceID: 2, Name: "Akira", Year: 1988, Poster: "p", Genres: "Animation"},
		{Kind: "movie", SourceID: 3, Name: "Le Samouraï", Year: 1967, Poster: "p", Genres: "Drame"},
		{Kind: "movie", SourceID: 4, Name: "Zodiac", Year: 2007, Poster: "p", Genres: "Drame"},
		{Kind: "movie", SourceID: 5, Name: "Sans affiche", Year: 2007},
		{Kind: "series", SourceID: 6, Name: "Dark", Year: 2017, Poster: "p"},
	}
	if err := st.Upsert(ctx, in, time.Now()); err != nil {
		t.Fatal(err)
	}
	for id, lang := range map[int64]string{1: "fr", 2: "ja", 3: "fr", 4: "en"} {
		if err := st.SetEnriched(ctx, id, &Enrichment{Lang: lang}); err != nil {
			t.Fatal(err)
		}
	}
	names := func(ts []Title) (out []string) {
		for _, t := range ts {
			out = append(out, t.Name)
		}
		return out
	}

	ts, total, err := st.Page(ctx, Filter{Kind: "movie", Lang: "fr"}, "name", 10, 0)
	if err != nil || total != 2 || len(ts) != 2 || ts[0].Name != "Amélie" {
		t.Fatalf("films français : %v %d %v", names(ts), total, err)
	}
	ts, total, _ = st.Page(ctx, Filter{Kind: "movie", MinYear: 2000, MaxYear: 2009}, "name", 1, 1)
	if total != 2 || len(ts) != 1 || ts[0].Name != "Zodiac" {
		t.Fatalf("années 2000, page 2 : %v %d", names(ts), total)
	}
	ts, _, _ = st.Page(ctx, Filter{Kind: "movie", Genre: "Drame"}, "year", 10, 0)
	if len(ts) != 2 || ts[0].Name != "Zodiac" {
		t.Fatalf("drames par année : %v", names(ts))
	}
	langs, decades, _, err := st.Facets(ctx, "movie", "", nil)
	if err != nil || len(langs) != 3 || langs[0] != (Count{"fr", 2}) {
		t.Fatalf("langues : %+v %v", langs, err)
	}
	if len(decades) != 3 || decades[0] != (Count{"2000", 2}) || decades[2] != (Count{"1960", 1}) {
		t.Fatalf("décennies : %+v", decades)
	}
	// Un enrichissement sans langue ne l'efface pas.
	if err := st.SetEnriched(ctx, 1, &Enrichment{}); err != nil {
		t.Fatal(err)
	}
	if _, total, _ := st.Page(ctx, Filter{Kind: "movie", Lang: "fr"}, "added", 10, 0); total != 2 {
		t.Fatalf("langue gardée : %d", total)
	}
}

func TestRefreshQualityAndFilter(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	in := []Title{
		{Kind: "movie", SourceID: 1, Name: "Dune", Year: 2021, Poster: "p"},
		{Kind: "movie", SourceID: 2, Name: "Amélie", Year: 2001, Poster: "p"},
	}
	if err := st.Upsert(ctx, in, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTech(ctx, 1, "4k-dv"); err != nil {
		t.Fatal(err)
	}
	fn := func(name, category, tech string) []string {
		if tech == "4k-dv" {
			return []string{"4k", "dv", "hdr"}
		}
		return nil
	}
	if err := st.RefreshQuality(ctx, 0, fn); err != nil {
		t.Fatal(err)
	}
	ts, total, err := st.Page(ctx, Filter{Kind: "movie", Quality: "dv"}, "name", 10, 0)
	if err != nil || total != 1 || ts[0].Name != "Dune" || strings.Join(ts[0].Quality, ",") != "4k,dv,hdr" {
		t.Fatalf("filtre Dolby Vision : %+v %d %v", ts, total, err)
	}
	_, _, q, err := st.Facets(ctx, "movie", "", []string{"4k", "dv", "hdr", "atmos"})
	if err != nil || len(q) != 3 || q[0] != (Count{"4k", 1}) {
		t.Fatalf("qualités : %+v %v", q, err)
	}
}

// Affiche du fournisseur : jamais son adresse dans le JSON, le relais de Kinoria à la place ; affiche TMDb telle quelle.
func TestProviderPosterIsRelayed(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	in := []Title{
		{Kind: "movie", SourceID: 1, Name: "Fournisseur", Poster: "http://fournisseur.test/img/1.jpg"},
		{Kind: "movie", SourceID: 2, Name: "TMDb", Poster: "https://image.tmdb.org/t/p/w500/a.jpg"},
	}
	if err := st.Upsert(ctx, in, time.Now()); err != nil {
		t.Fatal(err)
	}
	a, _ := st.Get(ctx, 1)
	b, _ := st.Get(ctx, 2)
	if a.Poster != "/api/titles/1/poster" || a.ProviderPoster != "http://fournisseur.test/img/1.jpg" {
		t.Fatalf("affiche du fournisseur : %+v", a)
	}
	if b.Poster != "https://image.tmdb.org/t/p/w500/a.jpg" || b.ProviderPoster != "" {
		t.Fatalf("affiche TMDb : %+v", b)
	}
	if j, _ := json.Marshal(a); strings.Contains(string(j), "fournisseur.test") {
		t.Fatalf("adresse du fournisseur dans le JSON : %s", j)
	}
}

// Recherche sans casse ni accents (ticket #74).
func TestSearchIgnoresCaseAndAccents(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	in := []Title{
		{Kind: "movie", SourceID: 1, Name: "Les Évadés", Year: 1994, Poster: "p"},
		{Kind: "movie", SourceID: 2, Name: "Les évadés de Santiago", Year: 2010, Poster: "p"},
		{Kind: "movie", SourceID: 3, Name: "Évasion", Year: 2013, Poster: "p"},
	}
	if err := st.Upsert(ctx, in, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"évadés", "evades", "ÉVADÉS", "  Les   evades "} {
		res, err := st.Search(ctx, q, 10)
		if err != nil || len(res) != 2 || res[0].Name != "Les Évadés" && res[0].Name != "Les évadés de Santiago" {
			t.Fatalf("%q : %+v %v", q, res, err)
		}
	}
	// Début du nom d'abord, puis début d'un mot.
	res, _ := st.Search(ctx, "eva", 10)
	if len(res) != 3 || res[0].Name != "Évasion" {
		t.Fatalf("eva : %+v", res)
	}
	if searchFold("L'Été  meurtrier !") != "l ete meurtrier" {
		t.Fatalf("searchFold : %q", searchFold("L'Été  meurtrier !"))
	}
}
