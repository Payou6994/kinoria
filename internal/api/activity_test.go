package api

import (
	"context"
	"testing"
)

func TestActivity(t *testing.T) {
	var a activity
	ctx1, cancel1 := context.WithCancel(context.Background())
	ctx2, cancel2 := context.WithCancel(context.Background())
	r1, ok := a.begin("1:movie:10", playing{User: "jeremy", What: "le film « X »", Device: "Chrome · Windows"}, cancel1)
	if !ok {
		t.Fatal("première requête refusée")
	}
	// Saut : deuxième requête de la même lecture, une seule ligne.
	r2, _ := a.begin("1:movie:10", playing{}, cancel2)
	list := a.list()
	if len(list) != 1 || list[0].User != "jeremy" || list[0].ID == "" {
		t.Fatalf("activité : %+v", list)
	}
	a.end("1:movie:10", r1)
	if len(a.list()) != 1 {
		t.Fatal("la lecture doit rester tant qu'une requête est ouverte")
	}
	// Arrêt : la requête restante est coupée, la lecture ne peut pas reprendre tout de suite.
	if !a.stop(list[0].ID) {
		t.Fatal("arrêt refusé")
	}
	if ctx2.Err() == nil {
		t.Fatal("requête non coupée")
	}
	_ = ctx1
	a.end("1:movie:10", r2)
	if _, ok := a.begin("1:movie:10", playing{}, func() {}); ok {
		t.Fatal("reprise acceptée juste après l'arrêt")
	}
	if _, ok := a.begin("2:movie:10", playing{}, func() {}); !ok {
		t.Fatal("un autre compte ne doit pas être bloqué")
	}
	if a.stop("inconnu") {
		t.Fatal("arrêt d'une lecture inconnue")
	}
}

func TestDeviceName(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36":         "Chrome · Windows",
		"Mozilla/5.0 (Windows NT 10.0) AppleWebKit/537.36 Chrome/131.0 Safari/537.36 Edg/131.0":                               "Edge · Windows",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Version/17.0 Mobile/15E148 Safari/604.1": "Safari · iOS",
		"Mozilla/5.0 (Linux; Android 11; AFTGOLDFF) AppleWebKit/537.36 Chrome/120.0 Mobile Safari/537.36 KinoriaTV":           "Kinoria TV",
		"KinoriaTV":           "Kinoria TV",
		"":                    "Appareil inconnu",
		"curl/8.0 (Linux)":    "Linux",
		"Firefox/120.0 (X11)": "Firefox",
	} {
		if got := deviceName(ua); got != want {
			t.Errorf("%q : %q, attendu %q", ua, got, want)
		}
	}
}
