package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestRecommendations(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	titles := []Title{
		{Kind: "movie", SourceID: 1, Name: "Heat", Poster: "p", TMDBID: "949"},
		{Kind: "movie", SourceID: 2, Name: "Collateral", Poster: "p", TMDBID: "1538"},
		{Kind: "movie", SourceID: 3, Name: "Collateral (VOST)", Poster: "p", TMDBID: "1538"},
		{Kind: "movie", SourceID: 4, Name: "Le Parrain", Poster: "p", TMDBID: "238"},
		{Kind: "movie", SourceID: 5, Name: "Casino", Poster: "p", TMDBID: "524"},
	}
	if err := st.Upsert(ctx, titles, time.Now()); err != nil {
		t.Fatal(err)
	}
	u, err := st.Setup(ctx, "admin", "motdepasse1")
	if err != nil {
		t.Fatal(err)
	}
	ps, _ := st.Profiles(ctx, u.ID)
	pid := ps[0].ID
	// Heat watched 40 min, Casino already started: it must not be recommended.
	if err := st.SaveProgress(ctx, pid, 1, "", 2400, 9000); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveProgress(ctx, pid, 5, "", 30, 9000); err != nil {
		t.Fatal(err)
	}
	recent, err := st.RecentlyWatched(ctx, pid, 3)
	if err != nil || len(recent) != 1 || recent[0].Name != "Heat" {
		t.Fatalf("recently watched = %v, %v (Casino: less than 5 min)", recent, err)
	}
	if at, _ := st.RecsFetched(ctx, "movie", "949"); !at.IsZero() {
		t.Fatal("recommendations already fetched")
	}
	if err := st.SetRecs(ctx, "movie", "949", []string{"524", "1538", "999", "238"}); err != nil {
		t.Fatal(err)
	}
	if at, _ := st.RecsFetched(ctx, "movie", "949"); at.IsZero() {
		t.Fatal("fetch date missing")
	}
	got, err := st.Recommended(ctx, pid, "movie", "949", 10)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, x := range got {
		names = append(names, x.Name)
	}
	// TMDb order, one version per title, without Casino (started) or 999 (not in the catalog).
	if len(names) != 2 || names[0] != "Collateral" || names[1] != "Le Parrain" {
		t.Fatalf("recommended = %v", names)
	}
}
