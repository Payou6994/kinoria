package xmltv

import (
	"bytes"
	"compress/gzip"
	"os"
	"testing"
	"time"

	"kinoria/internal/source"
)

func parseFile(t *testing.T, data []byte) (map[string][]string, []source.Programme) {
	t.Helper()
	chans := map[string][]string{}
	var progs []source.Programme
	err := Parse(bytes.NewReader(data), Handler{
		Channel:   func(id string, names []string) { chans[id] = names },
		Programme: func(p source.Programme) error { progs = append(progs, p); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return chans, progs
}

func TestParse(t *testing.T) {
	data, err := os.ReadFile("testdata.xml")
	if err != nil {
		t.Fatal(err)
	}
	for _, gz := range []bool{false, true} {
		in := data
		if gz {
			var b bytes.Buffer
			w := gzip.NewWriter(&b)
			w.Write(data)
			w.Close()
			in = b.Bytes()
		}
		chans, got := parseFile(t, in)
		if len(chans["TF1.fr"]) != 1 || chans["TF1.fr"][0] != "TF1" {
			t.Errorf("gz=%v chaînes : %v", gz, chans)
		}
		if len(got) != 3 {
			t.Fatalf("gz=%v : %d programmes : %+v", gz, len(got), got)
		}
		p := got[0]
		if p.Channel != "TF1.fr" || p.Title != "Le Juste Prix" || p.Description != "Jeu télévisé & cadeaux." || p.Category != "Jeu" ||
			p.Start.UTC().Hour() != 17 || p.Stop.Sub(p.Start) != time.Hour {
			t.Errorf("gz=%v premier programme : %+v", gz, p)
		}
		if got[2].Channel != "beIN1.fr" || got[2].Title != "Football" {
			t.Errorf("gz=%v dernier : %+v", gz, got[2])
		}
	}
}
