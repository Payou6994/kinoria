package api

import (
	"testing"

	"kinoria/internal/source"
)

func TestBareEpisodes(t *testing.T) {
	for name, want := range map[string]bool{
		"S01E01": true, "s1 e12": true, "Épisode 3": true, "Episode 10": true, "Ep. 4": true, "7": true,
		"Pilote": false, "La princesse": false, "S01E01 - Pilote": false,
	} {
		if got := episodeCode.MatchString(name); got != want {
			t.Errorf("%q: %v, want %v", name, got, want)
		}
	}
	if !bareEpisodes([]source.Episode{{Name: "S01E01"}, {Name: "S01E02"}}) {
		t.Error("numbered episodes only: to be completed")
	}
	if bareEpisodes([]source.Episode{{Name: "S01E01"}, {Name: "S01E02", Plot: "Résumé"}}) {
		t.Error("an overview is enough: nothing to complete")
	}
}
