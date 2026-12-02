package store

import (
	"context"
	"fmt"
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
	if got.ProviderPoster != "p.jpg" || got.Poster != fmt.Sprintf("/api/titles/%d/poster", got.ID) {
		t.Fatalf("sans affiche TMDb, l'affiche fournisseur doit rester (relayée) : %q %q", got.Poster, got.ProviderPoster)
	}
	if err := st.SetEnriched(ctx, got.ID, &Enrichment{Poster: "tmdb.jpg", Rating: 7.8, Votes: 500}); err != nil {
		t.Fatal(err)
	}
	if err := st.Upsert(ctx, []Title{base}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, _ = st.Get(ctx, got.ID); got.Poster != "tmdb.jpg" {
		t.Fatalf("l'affiche TMDb doit primer après une sync : %q", got.Poster)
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

func TestProfilesListAndPerson(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Upsert(ctx, []Title{{Kind: "movie", SourceID: 1, Name: "Heat", Poster: "p", TMDBID: "949"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.SetEnriched(ctx, 1, &Enrichment{Cast: []string{"Al Pacino", "Robert De Niro"}, Directors: []string{"Michael Mann"}, Popularity: 50}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Michael Mann", "Robert De Niro"} {
		if got, err := st.Person(ctx, name, 10); err != nil || len(got) != 1 {
			t.Fatalf("Person(%s) = %v, %v", name, got, err)
		}
	}
	if got, _ := st.Person(ctx, "Pacino", 10); len(got) != 0 {
		t.Fatalf("nom partiel ne doit pas correspondre : %v", got)
	}
	if err := st.Upsert(ctx, []Title{{Kind: "movie", SourceID: 2, Name: "Heat (VOST)", Poster: "p", TMDBID: "949"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTrending(ctx, "movie", []string{"603", "949"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Trending(ctx, Filter{Kind: "movie"}, 10); len(got) != 1 || got[0].Name != "Heat" || got[0].Directors[0] != "Michael Mann" {
		t.Fatalf("trending = %+v", got)
	}

	admin, err := st.Setup(ctx, "admin", "motdepasse1")
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreateProfile(ctx, admin.ID, " Jérémy ", "", 0)
	if err != nil || p.Name != "Jérémy" {
		t.Fatalf("CreateProfile = %+v, %v", p, err)
	}
	if _, err := st.CreateProfile(ctx, admin.ID, "Jérémy", "", 0); err != ErrConflict {
		t.Fatalf("doublon : %v", err)
	}
	if err := st.SetInList(ctx, p.ID, 1, true); err != nil {
		t.Fatal(err)
	}
	if l, _ := st.MyList(ctx, p.ID); len(l) != 1 || l[0].Name != "Heat" {
		t.Fatalf("MyList = %v", l)
	}
	if err := st.DeleteProfile(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if ids, _ := st.MyListIDs(ctx, p.ID); len(ids) != 0 {
		t.Fatalf("liste non supprimée avec le profil : %v", ids)
	}
}

// Les mieux notés : la note TMDb pondérée par les votes, pas un 10/10 sur quelques voix ni une note de fournisseur.
func TestRatingOrderUsesWeightedTMDbRating(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Upsert(ctx, []Title{
		{Kind: "series", SourceID: 1, Name: "Obscure", Poster: "p", Rating: 10, TMDBID: "1"},
		{Kind: "series", SourceID: 2, Name: "Classique", Poster: "p", Rating: 6, TMDBID: "2"},
		{Kind: "series", SourceID: 3, Name: "Fournisseur seul", Poster: "p", Rating: 10},
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	st.SetEnriched(ctx, 1, &Enrichment{Rating: 10, Votes: 60})
	st.SetEnriched(ctx, 2, &Enrichment{Rating: 8.6, Votes: 12000})
	rows, err := st.List(ctx, Filter{Kind: "series"}, "rating", 10)
	if err != nil || len(rows) != 2 || rows[0].Name != "Classique" || rows[0].Rating != 8.6 {
		t.Fatalf("classement = %+v, %v", rows, err)
	}
	// Trop peu de votes : la note affichée reste celle déjà connue.
	st.SetEnriched(ctx, 3, &Enrichment{Rating: 4, Votes: 5})
	if got, _ := st.Get(ctx, 3); got.Rating != 10 {
		t.Fatalf("note avec 5 votes : %v", got.Rating)
	}
}

func TestProfileLang(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, err := st.Setup(ctx, "admin", "motdepasse1")
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreateProfile(ctx, u.ID, "Marie", "en", 0)
	if err != nil || p.Lang != "en" {
		t.Fatalf("création : %v %+v", err, p)
	}
	if _, err := st.CreateProfile(ctx, u.ID, "Paul", "de", 0); err != ErrInvalid {
		t.Fatalf("langue inconnue acceptée : %v", err)
	}
	if _, err := st.UpdateProfile(ctx, p.ID, "Marie", "fr", 0); err != nil {
		t.Fatal(err)
	}
	ps, err := st.Profiles(ctx, u.ID)
	if err != nil || len(ps) != 2 || ps[1].Name != "Marie" || ps[1].Lang != "fr" {
		t.Fatalf("relecture : %v %+v", err, ps)
	}
}
