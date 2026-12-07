package tmdb

import "testing"

func TestSagaName(t *testing.T) {
	for in, want := range map[string]string{
		"Scary Movie - Saga":            "Scary Movie",
		"Harry Potter - Saga":           "Harry Potter",
		"Alien Collection":              "Alien",
		"La Vérité si je mens ! - Saga": "La Vérité si je mens !",
		"Saga":                          "Saga",
		"Le Seigneur des anneaux":       "Le Seigneur des anneaux",
	} {
		if got := SagaName(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
