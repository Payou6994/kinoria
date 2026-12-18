package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Titles being watched come first, then those in a list, then the latest additions; a title with one publication
// and no quality word is left out, whatever its rank.
func TestQualityCandidatesOrder(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	two := func(key int64) []Stream {
		return []Stream{{Kind: "movie", Key: key, Name: "A"}, {Kind: "movie", Key: key + 1000, Name: "B"}}
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := st.UpsertGroups(ctx, []Group{
		{Title: Title{Kind: "movie", SourceID: 1, Ident: "listed", Name: "Listed"}, Streams: two(1)},
		{Title: Title{Kind: "movie", SourceID: 2, Ident: "watched", Name: "Watched"}, Streams: two(2)},
		{Title: Title{Kind: "movie", SourceID: 3, Ident: "plain", Name: "Plain"}, Streams: []Stream{{Kind: "movie", Key: 3, Name: "Plain"}}},
		{Title: Title{Kind: "series", SourceID: 5, Ident: "show", Name: "Show"}, Streams: []Stream{{Kind: "series", Key: 5, Name: "Show", Category: "SERIES UHD"}}},
	}, old); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertGroups(ctx, []Group{
		{Title: Title{Kind: "movie", SourceID: 4, Ident: "new", Name: "New"}, Streams: []Stream{{Kind: "movie", Key: 4, Name: "New 4k"}}},
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	id := func(name string) int64 {
		var v int64
		if err := st.db.QueryRowContext(ctx, `SELECT id FROM titles WHERE name = ?`, name).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	u, err := st.CreateUser(ctx, "admin", "secret-password", true)
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreateProfile(ctx, u.ID, "Moi", "fr", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveProgress(ctx, p.ID, id("Watched"), "", 100, 5000); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveProgress(ctx, p.ID, id("Show"), "42", 100, 1500); err != nil {
		t.Fatal(err)
	}
	if err := st.SetInList(ctx, p.ID, id("Listed"), true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetInList(ctx, p.ID, id("Plain"), true); err != nil { // one publication, no quality word: left out
		t.Fatal(err)
	}

	got, err := st.QualityCandidates(ctx, 1, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("got %+v", got)
	}
	first := got[:2]
	slices.SortFunc(first, func(a, b QualityCandidate) int { return int(a.TitleID - b.TitleID) })
	want := []QualityCandidate{{TitleID: id("Watched"), Kind: "movie"}, {TitleID: id("Show"), Kind: "series", Episode: 42}}
	slices.SortFunc(want, func(a, b QualityCandidate) int { return int(a.TitleID - b.TitleID) })
	if !slices.Equal(first, want) {
		t.Fatalf("being watched: got %+v, want %+v", first, want)
	}
	rest := []QualityCandidate{{TitleID: id("Listed"), Kind: "movie"}, {TitleID: id("New"), Kind: "movie"}}
	if !slices.Equal(got[2:], rest) {
		t.Fatalf("then list and latest: got %+v, want %+v", got[2:], rest)
	}
}

// Quality words are matched as words: DVD or ADVENTURE do not promise Dolby Vision. A movie whose versions are all
// checked has nothing left, and titles to skip (series with nothing left) are left out.
func TestQualityCandidatesFilters(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	one := func(key int64, name, tags string) []Stream {
		return []Stream{{Kind: "movie", Key: key, Name: name, Tags: tags}}
	}
	if err := st.UpsertGroups(ctx, []Group{
		{Title: Title{Kind: "movie", SourceID: 1, Ident: "dvd", Name: "Adventure"}, Streams: one(1, "Adventure DVD", "")},
		{Title: Title{Kind: "movie", SourceID: 2, Ident: "dv", Name: "Named"}, Streams: one(2, "Named DV", "")},
		{Title: Title{Kind: "movie", SourceID: 3, Ident: "tag", Name: "Tagged"}, Streams: one(3, "Tagged", "VOSTFR,DV")},
		{Title: Title{Kind: "movie", SourceID: 4, Ident: "done", Name: "Done"}, Streams: []Stream{{Kind: "movie", Key: 4, Name: "Done"}, {Kind: "movie", Key: 1004, Name: "Done 4K"}}},
		{Title: Title{Kind: "movie", SourceID: 5, Ident: "half", Name: "Half"}, Streams: []Stream{{Kind: "movie", Key: 5, Name: "Half"}, {Kind: "movie", Key: 1005, Name: "Half 4K"}}},
		{Title: Title{Kind: "series", SourceID: 6, Ident: "show", Name: "Show"}, Streams: []Stream{{Kind: "series", Key: 6, Name: "Show 4K"}}},
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, k := range []int64{4, 1004, 5} {
		if err := st.SetStreamTech(ctx, "movie", k, `{"checked":5}`); err != nil {
			t.Fatal(err)
		}
	}
	id := func(name string) int64 {
		var v int64
		if err := st.db.QueryRowContext(ctx, `SELECT id FROM titles WHERE name = ?`, name).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	got, err := st.QualityCandidates(ctx, 10, 10, []int64{id("Show")})
	if err != nil {
		t.Fatal(err)
	}
	var names []int64
	for _, c := range got {
		names = append(names, c.TitleID)
	}
	slices.Sort(names)
	want := []int64{id("Named"), id("Tagged"), id("Half")}
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("got %v, want %v (Named, Tagged, Half)", names, want)
	}
}
