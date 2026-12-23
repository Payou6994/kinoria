package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestResetCatalogKeepsMyList(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	if err := st.Upsert(ctx, []Title{
		{Kind: "movie", SourceID: 1, UUID: "a", Name: "Dune", Year: 2021, TMDBID: "438631", Poster: "p"},
		{Kind: "movie", SourceID: 2, UUID: "b", Name: "Amélie", Year: 2001, Poster: "p"},
	}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO profiles (id, name, created_at) VALUES (1, 'P', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO mylist (profile_id, title_id, added_at) SELECT 1, id, 100 FROM titles`); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMeasures(ctx, "e1", 1, 1, 1, "mkv", 0, []byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := st.ResetCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if c, _ := st.Counts(ctx); c["movie"] != 0 {
		t.Fatalf("catalog not emptied: %v", c)
	}
	if _, have, err := st.Measures(ctx, "e1", 1, 1); err != nil || len(have) != 0 {
		t.Fatalf("measures of the former source's episodes left: %v, %v", have, err)
	}
	// New source: Dune comes back with its tmdb, Amélie by name + year (different case), under other IDs.
	if err := st.UpsertGroups(ctx, []Group{
		{Title: Title{Kind: "movie", SourceID: 900, Ident: "tmdb:438631", Name: "Dune", Year: 2021, TMDBID: "438631", Poster: "p"},
			Streams: []Stream{{Key: 900, Container: "mkv"}}},
		{Title: Title{Kind: "movie", SourceID: 901, Ident: "name:amelie:2001", Name: "AMÉLIE", Year: 2001, Poster: "p"},
			Streams: []Stream{{Key: 901, Container: "mp4"}}},
	}, now); err != nil {
		t.Fatal(err)
	}
	n, err := st.RelinkMyList(ctx)
	if err != nil || n != 2 {
		t.Fatalf("reattachment (tmdb, then name ignoring accents and case): %d, %v", n, err)
	}
	var pendingLeft int
	st.db.QueryRowContext(ctx, `SELECT count(*) FROM mylist_pending`).Scan(&pendingLeft)
	if pendingLeft != 0 {
		t.Fatalf("%d entries still pending", pendingLeft)
	}
}
