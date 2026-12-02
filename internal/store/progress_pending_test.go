package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestProgressSurvivesAccountChange(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	if err := st.Upsert(ctx, []Title{
		{Kind: "movie", SourceID: 1, Name: "Heat", Year: 1995, TMDBID: "949"},
		{Kind: "series", SourceID: 2, Name: "Lost", Year: 2004, TMDBID: "4607"},
	}, now); err != nil {
		t.Fatal(err)
	}
	u, err := st.Setup(ctx, "admin", "motdepasse1")
	if err != nil {
		t.Fatal(err)
	}
	ps, _ := st.Profiles(ctx, u.ID)
	pid := ps[0].ID
	// Ancien fournisseur : l'épisode S01E02 a l'identifiant 501.
	if err := st.SetEpisodes(ctx, 2, `[{"id":500,"season":1,"number":1},{"id":501,"season":1,"number":2}]`, now); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveProgress(ctx, pid, 1, "", 3000, 6000); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveProgress(ctx, pid, 2, "501", 600, 2400); err != nil {
		t.Fatal(err)
	}

	if err := st.ResetCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	// Nouveau fournisseur : autres identifiants de titres et d'épisodes.
	if err := st.Upsert(ctx, []Title{
		{Kind: "movie", SourceID: 71, Name: "Heat", Year: 1995, TMDBID: "949"},
		{Kind: "series", SourceID: 72, Name: "Lost", Year: 2004, TMDBID: "4607"},
	}, now); err != nil {
		t.Fatal(err)
	}
	if n, err := st.RelinkProgress(ctx); err != nil || n != 1 {
		t.Fatalf("film rattaché : %d, %v (l'épisode attend la liste de la série)", n, err)
	}
	movie, _ := st.matchTitle(ctx, "movie", "949", "Heat", 1995)
	series, _ := st.matchTitle(ctx, "series", "4607", "Lost", 2004)
	pos := func(title int64, key string) int {
		var p int
		_ = st.db.QueryRow(`SELECT position_s FROM progress WHERE profile_id = ? AND title_id = ? AND episode_key = ?`, pid, title, key).Scan(&p)
		return p
	}
	if pos(movie, "") != 3000 {
		t.Fatal("position du film perdue")
	}
	// Première ouverture de la série chez le nouveau fournisseur : S01E02 a l'identifiant 9002.
	if err := st.SetEpisodes(ctx, series, `[{"id":9001,"season":1,"number":1},{"id":9002,"season":1,"number":2}]`, now); err != nil {
		t.Fatal(err)
	}
	if pos(series, "9002") != 600 {
		t.Fatal("position de l'épisode non rattachée")
	}
	var left int
	_ = st.db.QueryRow(`SELECT count(*) FROM progress_pending`).Scan(&left)
	if left != 0 {
		t.Fatalf("%d positions encore en attente", left)
	}
}
