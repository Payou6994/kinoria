package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestLatinNames(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, known, _ := st.LatinName(ctx, 42); known {
		t.Fatal("personne jamais demandée connue")
	}
	if err := st.SetLatinName(ctx, 42, "Masahiro Motoki"); err != nil {
		t.Fatal(err)
	}
	if n, known, _ := st.LatinName(ctx, 42); !known || n != "Masahiro Motoki" {
		t.Fatalf("nom latin = %q %v", n, known)
	}
	// Fiches enrichies : seule celle aux noms non latins repasse par l'enrichissement.
	if err := st.Upsert(ctx, []Title{{Kind: "movie", SourceID: 1, Name: "A", TMDBID: "1"}, {Kind: "movie", SourceID: 2, Name: "B", TMDBID: "2"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	_ = st.SetEnriched(ctx, 1, &Enrichment{Cast: []string{"本木雅弘", "Masaki Suda"}})
	_ = st.SetEnriched(ctx, 2, &Enrichment{Cast: []string{"Helen Mirren"}})
	if err := reenrichNonLatin(st.db); err != nil {
		t.Fatal(err)
	}
	var pending int
	_ = st.db.QueryRow(`SELECT count(*) FROM titles WHERE enriched_at = 0`).Scan(&pending)
	if pending != 1 {
		t.Fatalf("%d fiches à refaire, 1 attendue", pending)
	}
}
