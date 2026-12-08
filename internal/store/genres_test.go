package store

import "testing"

func TestCanonGenres(t *testing.T) {
	for in, want := range map[string]string{
		"Animation,Action & Adventure,Comedy,Sci-Fi & Fantasy": "Animation,Action & Aventure,Comédie,Science-Fiction & Fantastique",
		"Drame,Drama,DRAMA":         "Drame",
		"Kids,War & Politics,Soap":  "Enfants,Guerre & Politique,Feuilleton",
		"Action &#38; Adventure,99": "Action & Aventure",
		"Policier / Thriller":       "Crime,Thriller",
		"Drame,Comédie":             "Drame,Comédie",
	} {
		if got := CanonGenres(in); got != want {
			t.Errorf("CanonGenres(%q) = %q, want %q", in, got, want)
		}
	}
}
