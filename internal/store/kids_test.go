package store

import "testing"

func TestKidsAllowed(t *testing.T) {
	cases := []struct {
		t      Title
		maxAge int
		want   bool
	}{
		{Title{CertAge: 12, Genres: "Drame"}, 0, true},              // adult profile
		{Title{CertAge: 10, Genres: "Aventure"}, 10, true},          // rated 10+
		{Title{CertAge: 12, Genres: "Familial"}, 10, false},         // rated 12+: the rating wins
		{Title{CertAge: -1, Genres: "Animation,Familial"}, 6, true}, // no rating, family genre
		{Title{CertAge: -1, Genres: "Animation,Action"}, 16, false}, // neither rating nor family genre
		{Title{CertAge: 0, Genres: "Documentaire"}, 6, true},        // all audiences
	}
	for i, c := range cases {
		if got := KidsAllowed(&c.t, c.maxAge); got != c.want {
			t.Errorf("case %d: %v, want %v", i, got, c.want)
		}
	}
}
