package catalog

import "testing"

func TestCleanName(t *testing.T) {
	cases := []struct {
		in   string
		year int
		want string
	}{
		{"FR | Pornocratie: Les nouvelles multinationales du sexe (2017)", 2017, "Pornocratie: Les nouvelles multinationales du sexe"},
		{"|FR| Le Grand Bleu (1988)", 1988, "Le Grand Bleu"},
		{"FR - Amélie (2001)", 0, "Amélie"},
		{"Blade Runner 2049 (2017)", 2017, "Blade Runner 2049"},
		{"Dune (2021)", 1984, "Dune (2021)"},
		{"MASH", 0, "MASH"},
		{"CSI: Miami", 2002, "CSI: Miami"},
		{"|| FR || the practice", 1997, "the practice"},
		{"|| FR || Power Book IV Force", 0, "Power Book IV Force"},
		{"FR || Vienna Blood", 0, "Vienna Blood"},
		{"Alien: Romulus", 2024, "Alien: Romulus"},
	}
	for _, c := range cases {
		if got := CleanName(c.in, c.year); got != c.want {
			t.Errorf("CleanName(%q, %d) = %q, want %q", c.in, c.year, got, c.want)
		}
	}
}
