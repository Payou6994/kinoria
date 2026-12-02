package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestProgressRules(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Upsert(ctx, []Title{{Kind: "movie", SourceID: 1, Name: "A"}, {Kind: "series", SourceID: 2, Name: "B"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	u, err := st.CreateUser(ctx, "moi", "motdepasse1", false)
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreateProfile(ctx, u.ID, "Moi", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	get := func(title int64) Progress {
		t.Helper()
		ps, err := st.TitleProgress(ctx, p.ID, title)
		if err != nil || len(ps) == 0 {
			t.Fatalf("progression : %v %v", ps, err)
		}
		return ps[0]
	}

	// Une lecture relancée puis quittée aussitôt ne perd pas la position atteinte.
	_ = st.SaveProgress(ctx, p.ID, 1, "", 1200, 6000)
	_ = st.SaveProgress(ctx, p.ID, 1, "", 5, 0)
	if g := get(1); g.Position != 1200 || g.Duration != 6000 || g.Finished {
		t.Fatalf("position gardée attendue : %+v", g)
	}
	// Générique atteint : fini ; revu depuis le début, la position repart de zéro.
	_ = st.SaveProgress(ctx, p.ID, 1, "", 5800, 6000)
	if !get(1).Finished {
		t.Fatal("film fini attendu")
	}
	_ = st.SaveProgress(ctx, p.ID, 1, "", 10, 6000)
	if g := get(1); g.Position != 10 || g.Finished {
		t.Fatalf("film revu du début : %+v", g)
	}

	// Série : la position la plus récente est celle du dernier épisode regardé.
	time.Sleep(5 * time.Millisecond)
	_ = st.SaveProgress(ctx, p.ID, 2, "11", 1500, 1500)
	time.Sleep(5 * time.Millisecond)
	_ = st.SaveProgress(ctx, p.ID, 2, "12", 300, 1500)
	latest, err := st.LatestProgress(ctx, p.ID, 10)
	if err != nil || len(latest) != 2 || latest[0].TitleID != 2 || latest[0].Episode != "12" || latest[1].TitleID != 1 {
		t.Fatalf("dernières lectures : %+v %v", latest, err)
	}
	if err := st.DeleteProgress(ctx, p.ID, 2); err != nil {
		t.Fatal(err)
	}
	if latest, _ := st.LatestProgress(ctx, p.ID, 10); len(latest) != 1 {
		t.Fatalf("série oubliée attendue : %+v", latest)
	}
	if !Finished(1420, 1500) || Finished(1400, 1500) || Finished(100, 0) || Finished(5000, 6000) {
		t.Fatal("règle de fin")
	}
}
