package catalog

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"kinoria/internal/source"
	"kinoria/internal/store"
)

// failingSource : source en panne.
type failingSource struct{ source.Source }

func (failingSource) Kind() string { return "fake" }
func (failingSource) Each(context.Context, string, func([]source.Item, int) error) error {
	return errors.New("fournisseur injoignable")
}

// Deux sources : un même film chez les deux = un titre, deux publications (clés marquées de leur source) ; une source
// en panne garde ses titres, l'autre est synchronisée et purgée normalement.
func TestTwoSources(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a := &fakeSource{movies: []source.Item{
		{Key: 10, Name: "Heat", Year: 1995, TMDBID: "949", Poster: "p", Container: "mkv"},
		{Key: 11, Name: "Collateral", Year: 2004, TMDBID: "1538", Poster: "p", Container: "mkv"},
	}}
	b := &fakeSource{movies: []source.Item{
		{Key: 10, Name: "Heat (VOST)", Year: 1995, TMDBID: "949", Poster: "p", Container: "mp4"}, // même clé que chez a
		{Key: 20, Name: "Ronin", Year: 1998, TMDBID: "8195", Poster: "p", Container: "mkv"},
	}}
	var srcB source.Source = b
	sy := NewSyncer(st, func() ([]Entry, Options) { return []Entry{{ID: 1, Src: a}, {ID: 2, Src: srcB}}, Options{} })
	if !sy.Run(ctx) || sy.Status().Error != "" {
		t.Fatalf("synchro : %+v", sy.Status())
	}
	if n := countTitles(t, st); n != 3 {
		t.Fatalf("3 titres attendus (Heat regroupé), %d", n)
	}
	heat := findTitle(t, st, "Heat")
	streams, _ := st.Streams(ctx, heat.ID)
	if len(streams) != 2 || streams[0].Key != 10 || streams[1].Key != store.EncodeKey(2, 10) {
		t.Fatalf("publications de Heat : %+v", streams)
	}
	if sid, k := store.DecodeKey(streams[1].Key); sid != 2 || k != 10 {
		t.Fatalf("clé décodée : %d %d", sid, k)
	}

	// La source n° 2 tombe en panne : ses titres restent ; la n° 1 retire Collateral.
	time.Sleep(1100 * time.Millisecond)
	srcB = failingSource{}
	a.movies = a.movies[:1]
	sy.Run(ctx)
	if n := countTitles(t, st); n != 2 {
		t.Fatalf("après la panne de la source n° 2 : %d titres (Heat et Ronin attendus)", n)
	}
	findTitle(t, st, "Ronin")
}

func TestKeyEncoding(t *testing.T) {
	if store.EncodeKey(1, 2648217) != 2648217 {
		t.Fatal("la source n° 1 garde ses clés")
	}
	k := store.EncodeKey(3, 2648217)
	if sid, key := store.DecodeKey(k); sid != 3 || key != 2648217 {
		t.Fatalf("décodage : %d %d", sid, key)
	}
	lo, hi := store.KeyRange(2)
	if !(lo <= store.EncodeKey(2, 0) && store.EncodeKey(2, 1<<39) <= hi && store.EncodeKey(3, 0) > hi) {
		t.Fatal("bornes de la source n° 2")
	}
}
