package xtream

import (
	"context"
	"os"
	"testing"
	"time"

	"kinoria/internal/source"
)

func TestChannels(t *testing.T) {
	_, c := fakeServer(t, map[string]string{"get_live_categories": "live_categories.json", "get_live_streams": "live_streams.json"})
	var _ source.Live = c
	chs, err := c.Channels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Film glissé dans la liste et entrée sans nom écartés.
	if len(chs) != 5 {
		t.Fatalf("%d chaînes : %+v", len(chs), chs)
	}
	tf1 := chs[0]
	if tf1.Key != 5001 || tf1.Num != 1 || tf1.Name != "FR | TF1 HD" || tf1.Category != "FR | GÉNÉRALISTES" || tf1.EPGID != "TF1.fr" ||
		!tf1.Archive || tf1.Logo != "http://logos.example/tf1.png" {
		t.Errorf("TF1 : %+v", tf1)
	}
	if f2 := chs[1]; f2.Key != 5002 || f2.EPGID != "" || f2.Archive {
		t.Errorf("France 2 : %+v", f2)
	}
	if chs[4].Category != NoCategory {
		t.Errorf("catégorie inconnue : %q", chs[4].Category)
	}
}

func TestLiveStreamURL(t *testing.T) {
	c := New(Config{URL: "http://p.example", Username: "u", Password: "p"})
	if got := c.StreamURL("live", 5001, "ts"); got != "http://p.example/live/u/p/5001.ts" {
		t.Errorf("adresse : %s", got)
	}
}

func TestGuide(t *testing.T) {
	f, err := os.Open("testdata/xmltv.xml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var got []source.Programme
	if err := parseXMLTV(f, func(p source.Programme) error { got = append(got, p); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("%d programmes : %+v", len(got), got)
	}
	p := got[0]
	if p.Channel != "TF1.fr" || p.Title != "Le Juste Prix" || p.Description != "Jeu télévisé & cadeaux." || p.Category != "Jeu" ||
		p.Start.UTC().Hour() != 17 || p.Stop.Sub(p.Start) != time.Hour {
		t.Errorf("premier programme : %+v", p)
	}
	if got[2].Channel != "beIN1.fr" || got[2].Title != "Football" {
		t.Errorf("dernier : %+v", got[2])
	}
}
