package api

import "testing"

func TestStreamLeases(t *testing.T) {
	var l streamLeases
	if !l.acquire("1:movie:10", 2) || !l.acquire("1:movie:11", 2) {
		t.Fatal("deux lectures autorisées")
	}
	if l.acquire("2:movie:12", 2) {
		t.Fatal("troisième lecture refusée")
	}
	if !l.acquire("1:movie:10", 2) {
		t.Fatal("un saut sur la même lecture ne compte pas comme une nouvelle connexion")
	}
	l.release("1:movie:10")
	if l.acquire("2:movie:12", 2) {
		t.Fatal("la lecture 10 a encore une requête ouverte")
	}
	l.release("1:movie:10")
	if !l.acquire("2:movie:12", 2) || l.active() != 2 {
		t.Fatalf("place libérée : %d lectures", l.active())
	}
	if !l.acquire("3:x", 0) {
		t.Fatal("max 0 : pas de limite")
	}
	// Dernière requête fermée : la lecture reste reconnue un instant (saut du lecteur natif), sans occuper de place.
	l.release("3:x")
	if !l.holds("3:x") || l.holds("4:y") {
		t.Fatal("délai de grâce après la dernière requête")
	}
}
