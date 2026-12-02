package store

import "testing"

func TestKidsAllowed(t *testing.T) {
	cases := []struct {
		t      Title
		maxAge int
		want   bool
	}{
		{Title{CertAge: 12, Genres: "Drame"}, 0, true},              // profil adulte
		{Title{CertAge: 10, Genres: "Aventure"}, 10, true},          // classé 10 ans
		{Title{CertAge: 12, Genres: "Familial"}, 10, false},         // classé 12 ans : la classification l'emporte
		{Title{CertAge: -1, Genres: "Animation,Familial"}, 6, true}, // sans classification, genre familial
		{Title{CertAge: -1, Genres: "Animation,Action"}, 16, false}, // sans classification ni genre familial
		{Title{CertAge: 0, Genres: "Documentaire"}, 6, true},        // tous publics
	}
	for i, c := range cases {
		if got := KidsAllowed(&c.t, c.maxAge); got != c.want {
			t.Errorf("cas %d : %v, attendu %v", i, got, c.want)
		}
	}
}
