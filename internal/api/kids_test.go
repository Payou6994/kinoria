package api

import (
	"testing"

	"kinoria/internal/store"
)

func TestKidsChannels(t *testing.T) {
	v := viewer{maxAge: 10, denied: map[string]bool{}}
	for _, c := range []store.Channel{{Name: "GULLI", Category: "FRANCE HD"}, {Name: "Disney Junior", Category: "x"}, {Name: "X", Category: "ⓘTV ║ KIDS"}} {
		if !v.allowsChannel(c) {
			t.Errorf("chaîne jeunesse refusée : %+v", c)
		}
	}
	for _, c := range []store.Channel{{Name: "TF1 FHD", Category: "ⓘTV ║ FRANCE FHD"}, {Name: "RMC Sport 1", Category: "SPORTS FR"},
		{Name: "MARIÉS DEUX ENFANTS TV", Category: "ⓘTV ║ SÉRIES FR"}, {Name: "DISNEYPLUS EVENTS 1 HD", Category: "ⓘTV ║ SPORTS FR"}} {
		if v.allowsChannel(c) {
			t.Errorf("chaîne adulte permise : %+v", c)
		}
	}
	if (viewer{denied: map[string]bool{}}).allowsChannel(store.Channel{Name: "TF1 FHD"}) != true {
		t.Error("profil adulte : chaîne refusée")
	}
}
