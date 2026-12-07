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
		t.Fatalf("French movies: %v %d %v", names(ts), total, err)
	}
	ts, total, _ = st.Page(ctx, Filter{Kind: "movie", MinYear: 2000, MaxYear: 2009}, "name", 1, 1)
	if total != 2 || len(ts) != 1 || ts[0].Name != "Zodiac" {
		t.Fatalf("2000s, page 2: %v %d", names(ts), total)
	}
	ts, _, _ = st.Page(ctx, Filter{Kind: "movie", Genre: "Drame"}, "year", 10, 0)
	if len(ts) != 2 || ts[0].Name != "Zodiac" {
		t.Fatalf("dramas by year: %v", names(ts))
	}
	langs, decades, _, err := st.Facets(ctx, "movie", "", nil)
	if err != nil || len(langs) != 3 || langs[0] != (Count{"fr", 2}) {
		t.Fatalf("languages: %+v %v", langs, err)
	}
	if len(decades) != 3 || decades[0] != (Count{"2000", 2}) || decades[2] != (Count{"1960", 1}) {
		t.Fatalf("decades: %+v", decades)
	}
	// An enrichment without a language does not erase it.
	if err := st.SetEnriched(ctx, 1, &Enrichment{}); err != nil {
		t.Fatal(err)
	}
	if _, total, _ := st.Page(ctx, Filter{Kind: "movie", Lang: "fr"}, "added", 10, 0); total != 2 {
		t.Fatalf("language kept: %d", total)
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
		t.Fatalf("Dolby Vision filter: %+v %d %v", ts, total, err)
	}
	_, _, q, err := st.Facets(ctx, "movie", "", []string{"4k", "dv", "hdr", "atmos"})
	if err != nil || len(q) != 3 || q[0] != (Count{"4k", 1}) {
		t.Fatalf("qualities: %+v %v", q, err)
	}
	// A title that lost its qualities is cleared by the next full refresh (only it is rewritten, ticket #158).
	if err := st.SetTech(ctx, 1, "sd"); err != nil {
		t.Fatal(err)
	}
	if err := st.RefreshQuality(ctx, 0, fn); err != nil {
		t.Fatal(err)
	}
	if _, total, _ := st.Page(ctx, Filter{Kind: "movie", Quality: "dv"}, "name", 10, 0); total != 0 {
		t.Fatalf("lost quality still filtered: %d", total)
	}
}

// Provider poster: never its address in the JSON, Kinoria's relay instead; TMDb poster as is.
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
		t.Fatalf("provider poster: %+v", a)
	}
	if b.Poster != "https://image.tmdb.org/t/p/w500/a.jpg" || b.ProviderPoster != "" {
		t.Fatalf("TMDb poster: %+v", b)
	}
	if j, _ := json.Marshal(a); strings.Contains(string(j), "fournisseur.test") {
		t.Fatalf("provider address in the JSON: %s", j)
	}
}

// Search ignoring case and accents (ticket #74).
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
			t.Fatalf("%q: %+v %v", q, res, err)
		}
	}
	// Start of the name first, then start of a word.
	res, _ := st.Search(ctx, "eva", 10)
	if len(res) != 3 || res[0].Name != "Évasion" {
		t.Fatalf("eva: %+v", res)
	}
	if searchFold("L'Été  meurtrier !") != "l ete meurtrier" {
		t.Fatalf("searchFold: %q", searchFold("L'Été  meurtrier !"))
	}
}

// The trigram index (ticket #158) follows titles: renamed, removed, and the person pages through it too.
func TestSearchIndexFollowsTitles(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	in := []Title{
		{Kind: "movie", SourceID: 1, Name: "Interstellar", Year: 2014, Poster: "p"},
		{Kind: "movie", SourceID: 2, Name: "Le Prestige", Year: 2006, Poster: "p"},
	}
	if err := st.Upsert(ctx, in, time.Now()); err != nil {
		t.Fatal(err)
	}
	names := func(q string) []string {
		res, err := st.Search(ctx, q, 10)
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		var out []string
		for _, r := range res {
			out = append(out, r.Name)
		}
		return out
	}
	if got := names("stell"); len(got) != 1 || got[0] != "Interstellar" {
		t.Fatalf("stell: %v", got)
	}
	if got := names("pr"); len(got) != 1 { // under three characters: LIKE
		t.Fatalf("pr: %v", got)
	}
	in[1].Name = "The Prestige"
	if err := st.Upsert(ctx, in[1:], time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := names("le prestige"); len(got) != 0 {
		t.Fatalf("old name still found: %v", got)
	}
	if got := names("the prest"); len(got) != 1 {
		t.Fatalf("new name: %v", got)
	}
	// The cast comes from enrichment (an UPDATE): the index follows it.
	if _, err := st.db.ExecContext(ctx, `UPDATE titles SET cast_names = 'Matthew McConaughey|Anne Hathaway' WHERE source_id = 1`); err != nil {
		t.Fatal(err)
	}
	if res, err := st.Person(ctx, "Anne Hathaway", 10); err != nil || len(res) != 1 {
		t.Fatalf("person: %+v %v", res, err)
	}
	if res, _ := st.Person(ctx, "Anne Hath", 10); len(res) != 0 {
		t.Fatalf("partial name matched a person: %+v", res)
	}
	if _, err := st.db.ExecContext(ctx, `DELETE FROM titles WHERE source_id = 1`); err != nil {
		t.Fatal(err)
	}
	if got := names("stell"); len(got) != 0 {
		t.Fatalf("deleted title still found: %v", got)
	}
}

// A saga's films come in release order, once each (ticket #235); a movie read without a collection leaves the queue.
func TestCollectionTitles(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	in := []Title{
		{Kind: "movie", SourceID: 1, Name: "La Chambre des secrets", Year: 2002, TMDBID: "672", Poster: "p"},
		{Kind: "movie", SourceID: 2, Name: "À l'école des sorciers", Year: 2001, TMDBID: "671", Poster: "p"},
		{Kind: "movie", SourceID: 3, Name: "Heat", Year: 1995, TMDBID: "949", Poster: "p"},
	}
	if err := st.Upsert(ctx, in, time.Now()); err != nil {
		t.Fatal(err)
	}
	pending, _ := st.PendingEnrich(ctx, 10)
	if len(pending) != 3 {
		t.Fatalf("pending before: %d", len(pending))
	}
	for _, p := range pending {
		e := &Enrichment{Description: "x"}
		if p.TMDBID != "949" {
			e.CollectionID, e.Collection = 1241, "Harry Potter"
		}
		if err := st.SetEnriched(ctx, p.ID, e); err != nil {
			t.Fatal(err)
		}
	}
	if pending, _ := st.PendingEnrich(ctx, 10); len(pending) != 0 {
		t.Fatalf("still pending: %+v", pending)
	}
	got, err := st.CollectionTitles(ctx, 1241)
	if err != nil || len(got) != 2 || got[0].Year != 2001 || got[1].Year != 2002 || got[0].Collection != "Harry Potter" || got[0].CollectionID != 1241 {
		t.Fatalf("saga: %+v %v", got, err)
	}
}
