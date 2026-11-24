package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestUpsertKeepsEnrichment(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	base := Title{Kind: "movie", SourceID: 1, Name: "Dune", Year: 2021, Rating: 7.8, Poster: "p.jpg", TMDBID: "438631"}
	if err := st.Upsert(ctx, []Title{base}, time.Now()); err != nil {
		t.Fatal(err)
	}
	pending, err := st.PendingEnrich(ctx, 10)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending = %v, %v", pending, err)
	}
	if err := st.SetEnriched(ctx, pending[0].ID, &Enrichment{Description: "Paul Atréides…", Genres: "Science-Fiction,Aventure", Backdrop: "b.jpg"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Upsert(ctx, []Title{base}, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := st.Get(ctx, pending[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Description != "Paul Atréides…" || got.Genres != "Science-Fiction,Aventure" || got.Backdrop != "b.jpg" || got.Rating != 7.8 {
		t.Fatalf("enrichissement écrasé : %+v", got)
	}
	if p, _ := st.PendingEnrich(ctx, 10); len(p) != 0 {
		t.Fatalf("titre encore en attente : %v", p)
	}
	rows, err := st.List(ctx, Filter{Kind: "movie", Genre: "Aventure"}, "rating", 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("ByGenre = %v, %v", rows, err)
	}
}
