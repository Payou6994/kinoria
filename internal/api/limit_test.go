package api

import (
	"strings"
	"testing"
)

func TestStreamLeases(t *testing.T) {
	var l streamLeases
	if !l.acquire("1:movie:10", 2, holder{user: "moi", what: "1:movie:10"}) || !l.acquire("1:movie:11", 2, holder{user: "moi", what: "1:movie:11"}) {
		t.Fatal("deux lectures autorisées")
	}
	if l.acquire("2:movie:12", 2, holder{user: "moi", what: "2:movie:12"}) {
		t.Fatal("troisième lecture refusée")
	}
	if !l.acquire("1:movie:10", 2, holder{user: "moi", what: "1:movie:10"}) {
		t.Fatal("un saut sur la même lecture ne compte pas comme une nouvelle connexion")
	}
	l.release("1:movie:10")
	if l.acquire("2:movie:12", 2, holder{user: "moi", what: "2:movie:12"}) {
		t.Fatal("la lecture 10 a encore une requête ouverte")
	}
	l.release("1:movie:10")
	if !l.acquire("2:movie:12", 2, holder{user: "moi", what: "2:movie:12"}) || l.active() != 2 {
		t.Fatalf("place libérée : %d lectures", l.active())
	}
	if !l.acquire("3:x", 0, holder{user: "moi", what: "3:x"}) {
		t.Fatal("max 0 : pas de limite")
	}
	// Dernière requête fermée : la lecture reste reconnue un instant (saut du lecteur natif), sans occuper de place.
	l.release("3:x")
	if !l.holds("3:x") || l.holds("4:y") {
		t.Fatal("délai de grâce après la dernière requête")
	}
}

func TestBusyMessage(t *testing.T) {
	var l streamLeases
	if msg := l.busyMessage(0, 1, true); !strings.Contains(msg, "hors de Kinoria") {
		t.Errorf("aucune lecture dans Kinoria : %s", msg)
	}
	l.acquire("1:movie:10", 2, holder{user: "jeremy", what: "le film « Inception »"})
	l.acquire("0:live:5", 2, holder{user: "salon", what: "la chaîne TF1"})
	msg := l.busyMessage(0, 2, true)
	if !strings.Contains(msg, "jeremy regarde le film « Inception » depuis moins d'une minute") || !strings.Contains(msg, "salon regarde la chaîne TF1") {
		t.Errorf("message : %s", msg)
	}
	l.release("1:movie:10")
	if strings.Contains(l.busyMessage(0, 2, true), "Inception") {
		t.Error("lecture terminée encore citée")
	}
}

// Une lecture fermée à l'instant compte encore chez le fournisseur : elle est retirée de son compteur.
func TestRecentlyClosed(t *testing.T) {
	var l streamLeases
	if !l.acquire("1:film:1", 1, holder{uid: 1, user: "a", what: "le film « A »"}) {
		t.Fatal("première lecture refusée")
	}
	if l.recentlyClosed(0) != 0 {
		t.Fatal("lecture en cours comptée comme fermée")
	}
	l.release("1:film:1")
	if l.recentlyClosed(0) != 1 {
		t.Fatal("lecture fermée à l'instant non comptée")
	}
	l.acquire("1:film:1", 1, holder{uid: 1, user: "a", what: "le film « A »"})
	if l.recentlyClosed(0) != 0 {
		t.Fatal("lecture reprise comptée comme fermée")
	}
}
