package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestCreditsSeasonAndEpisodes(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()

	if c, err := st.CreditsSeason(ctx, 7, 1); err != nil || c != nil {
		t.Fatalf("season not learned: %v %v", c, err)
	}
	in := CreditsSeason{TitleID: 7, Season: 1, Intro: []uint32{1, 2, 3}, Credits: []uint32{4, 5}, Chaptered: true, IntroChapter: 1, IntroLen: 17}
	if err := st.SaveCreditsSeason(ctx, in); err != nil {
		t.Fatal(err)
	}
	c, err := st.CreditsSeason(ctx, 7, 1)
	if err != nil || c == nil || !slices.Equal(c.Intro, in.Intro) || !slices.Equal(c.Credits, in.Credits) || !c.Chaptered ||
		c.IntroChapter != 1 || c.IntroLen != 17 {
		t.Fatalf("season read back: %+v %v", c, err)
	}

	_ = st.MarkEpisodeLearned(ctx, "e1", 7, 1, 40, 1500)
	_ = st.MarkEpisodeLearned(ctx, "e2", 7, 1, -1, -1)
	if got, _ := st.LearnedEpisodes(ctx, 7); !got["e1"] || !got["e2"] || len(got) != 2 {
		t.Fatalf("learned episodes: %v", got)
	}
	if err := st.ForgetCredits(ctx, 7); err != nil {
		t.Fatal(err)
	}
	if c, _ := st.CreditsSeason(ctx, 7, 1); c != nil {
		t.Fatal("season not forgotten")
	}
	if got, _ := st.LearnedEpisodes(ctx, 7); len(got) != 0 {
		t.Fatalf("episodes not forgotten: %v", got)
	}
}

// Series being watched come first, then those in a list, then the latest additions; films never.
func TestCreditsCandidates(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	old := time.Now().Add(-48 * time.Hour)
	if err := st.Upsert(ctx, []Title{
		{Kind: "series", SourceID: 1, Name: "Listed"},
		{Kind: "series", SourceID: 2, Name: "Watched"},
		{Kind: "movie", SourceID: 3, Name: "A film"},
	}, old); err != nil {
		t.Fatal(err)
	}
	if err := st.Upsert(ctx, []Title{{Kind: "series", SourceID: 4, Name: "New"}}, time.Now()); err != nil {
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
	if err := st.SaveProgress(ctx, p.ID, id("Watched"), "42", 100, 1500); err != nil {
		t.Fatal(err)
	}
	if err := st.SetInList(ctx, p.ID, id("Listed"), true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetInList(ctx, p.ID, id("A film"), true); err != nil {
		t.Fatal(err)
	}

	got, err := st.CreditsCandidates(ctx, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	want := []CreditsCandidate{{TitleID: id("Watched"), Episode: 42}, {TitleID: id("Listed")}, {TitleID: id("New")}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestLearnedSeasons(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if err := st.Upsert(ctx, []Title{{Kind: "series", SourceID: 1, Name: "Dark"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	var id int64
	_ = st.db.QueryRowContext(ctx, `SELECT id FROM titles`).Scan(&id)
	_ = st.SaveCreditsSeason(ctx, CreditsSeason{TitleID: id, Season: 1, Chaptered: true})
	for _, u := range []string{"a", "b", "c"} {
		_ = st.MarkEpisodeLearned(ctx, u, id, 1, -1, -1)
	}
	_ = st.SetEpisodeMarkers(ctx, "a", Markers{IntroStart: 1, IntroEnd: 20, CreditsStart: 1500, Source: MarkersLearned})
	_ = st.SetEpisodeMarkers(ctx, "b", Markers{IntroStart: -1, IntroEnd: -1, CreditsStart: 1400, Source: MarkersLearned})
	got, err := st.LearnedSeasons(ctx, 10)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v %v", got, err)
	}
	if g := got[0]; g.Name != "Dark" || g.Season != 1 || !g.Chaptered || g.Episodes != 3 || g.Intro != 1 || g.Credits != 2 {
		t.Fatalf("got %+v", g)
	}
}
