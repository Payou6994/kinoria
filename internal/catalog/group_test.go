package catalog

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"kinoria/internal/source"
	"kinoria/internal/store"
)

func TestStripTags(t *testing.T) {
	cases := []struct {
		in   string
		want string
		tags []string
	}{
		{"Hurlevent 4K", "Hurlevent", []string{"4K"}},
		{"Le Hobbit (MULTI) 1080p", "Le Hobbit", []string{"MULTI", "1080P"}},
		{"Hot Spot 4K (VOSTFR)", "Hot Spot", []string{"4K", "VOSTFR"}},
		{"The French Connection", "The French Connection", nil},
		{"65", "65", nil},
		{"AKA", "AKA", nil},
		{"IF", "IF", nil},
		{"HD", "HD", nil},
		{"Dune [HDR10]", "Dune", []string{"HDR10"}},
	}
	for _, c := range cases {
		got, tags := StripTags(c.in)
		if got != c.want || !reflect.DeepEqual(tags, c.tags) {
			t.Errorf("StripTags(%q) = %q %v, attendu %q %v", c.in, got, tags, c.want, c.tags)
		}
	}
	if n, _ := DisplayName("FR ┃ Dune 4K (2021)", 2021); n != "Dune" {
		t.Errorf("barre Unicode et étiquette : %q", n)
	}
}

func TestIdentKey(t *testing.T) {
	cases := map[string][4]any{
		"tmdb:333371":             {"333371", "tt1179933", "x", 2016},
		"imdb:tt1179933":          {"0", "TT1179933", "x", 2016},
		"name:ameliepoulain:2001": {"", "", "Amélie  Poulain !", 2001},
		"name:mash":               {"", "", "M*A*S*H", 0},
	}
	for want, c := range cases {
		if got := IdentKey(c[0].(string), c[1].(string), c[2].(string), c[3].(int)); got != want {
			t.Errorf("IdentKey(%v) = %q, attendu %q", c, got, want)
		}
	}
}

func TestGroup(t *testing.T) {
	items := []source.Item{
		{Key: 30, Name: "FR | 10 Cloverfield Lane (2016)", Year: 2016, TMDBID: "333371", Category: "|FR| DRAME", Container: "mkv", Poster: "p30"},
		{Key: 10, Name: "FR | 10 Cloverfield Lane 4K (2016)", Year: 2016, TMDBID: "333371", Category: "|FR| 4K DOLBY VISION", Container: "mkv",
			Added: time.Unix(2000, 0)},
		{Key: 20, Name: "Hurlevent 4K", Year: 2026, Description: "Lande"},
		{Key: 21, Name: "Hurlevent", Year: 2026, Poster: "p21", Added: time.Unix(1000, 0)},
		{Key: 22, Name: "Hurlevent", Year: 1992},
		{Key: 40, Name: "Téléréalité du soir", Genres: "Reality"},
		{Key: 0, Name: "sans clé"},
	}
	groups, skipped := Group("movie", items, []string{"reality"})
	if skipped != 1 || len(groups) != 3 {
		t.Fatalf("3 titres et 1 exclu attendus : %d %+v", skipped, groups)
	}
	clover := groups[0]
	if clover.Title.Ident != "tmdb:333371" || clover.Title.SourceID != 10 || clover.Title.Name != "10 Cloverfield Lane" ||
		clover.Title.Poster != "p30" || clover.Title.AddedAt != 2000 || len(clover.Streams) != 2 {
		t.Errorf("regroupement par tmdb (plus petite clé, champs complétés) : %+v", clover)
	}
	if clover.Streams[1].Tags != "4K" || clover.Streams[1].Category != "|FR| 4K DOLBY VISION" {
		t.Errorf("étiquettes de la version 4K : %+v", clover.Streams[1])
	}
	wuth := groups[1]
	if wuth.Title.Ident != "name:hurlevent:2026" || len(wuth.Streams) != 2 || wuth.Title.Description != "Lande" ||
		wuth.Title.Poster != "p21" || wuth.Title.AddedAt != 1000 {
		t.Errorf("regroupement par nom et année : %+v", wuth)
	}
	if groups[2].Title.Ident != "name:hurlevent:1992" {
		t.Errorf("même nom, autre année : titre séparé : %+v", groups[2])
	}
}

// fakeSource livre des publications non regroupées, comme Xtream.
type fakeSource struct {
	source.Source
	movies []source.Item
}

func (f *fakeSource) Kind() string { return "fake" }
func (f *fakeSource) Each(ctx context.Context, kind string, fn func([]source.Item, int) error) error {
	if kind != "movie" {
		return fn(nil, 0)
	}
	return fn(f.movies, len(f.movies))
}

func TestGroupedSyncAndSafeguards(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src := &fakeSource{}
	for i := 1; i <= 150; i++ {
		src.movies = append(src.movies, source.Item{Key: int64(i), Name: "Film " + itoa(i), Year: 2000, Poster: "p", Container: "mkv"})
	}
	// Doublon 4K du film 1, publié avec une clé plus grande.
	src.movies = append(src.movies, source.Item{Key: 1001, Name: "Film 1 4K", Year: 2000, Category: "4K", Container: "mkv"})
	sy := NewSyncer(st, func() ([]Entry, Options) { return []Entry{{ID: 1, Src: src}}, Options{} })
	if !sy.Run(ctx) || sy.Status().Error != "" || sy.Status().Movies != 150 {
		t.Fatalf("première synchro : %+v", sy.Status())
	}
	if n := countTitles(t, st); n != 150 {
		t.Fatalf("150 titres attendus, %d", n)
	}
	first := findTitle(t, st, "Film 1")
	streams, err := st.Streams(ctx, first.ID)
	if err != nil || len(streams) != 2 || streams[1].Key != 1001 || streams[1].Tags != "4K" {
		t.Fatalf("versions du film 1 : %+v, %v", streams, err)
	}

	// Liste vide (panne) : rien n'est supprimé.
	saved := src.movies
	src.movies = nil
	sy.Run(ctx)
	if n := countTitles(t, st); n != 150 || len(sy.Status().Warnings) == 0 {
		t.Fatalf("liste vide : %d titres, avertissements %v", n, sy.Status().Warnings)
	}

	// Plus de 20 % du catalogue disparaît : suppression suspendue.
	time.Sleep(1100 * time.Millisecond) // les dates de passage sont à la seconde
	src.movies = saved[:100]
	sy.Run(ctx)
	if n := countTitles(t, st); n != 150 {
		t.Fatalf("disparition massive : %d titres (aucun ne doit être supprimé)", n)
	}

	// Quelques disparitions : suppression normale, l'id du titre regroupé reste stable.
	time.Sleep(1100 * time.Millisecond)
	src.movies = append(append([]source.Item{}, saved[:140]...), saved[150])
	sy.Run(ctx)
	if n := countTitles(t, st); n != 140 {
		t.Fatalf("10 disparitions : %d titres", n)
	}
	if again := findTitle(t, st, "Film 1"); again.ID != first.ID {
		t.Fatalf("id du titre changé : %d → %d", first.ID, again.ID)
	}
}

func countTitles(t *testing.T, st *store.Store) int {
	t.Helper()
	c, err := st.Counts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return c["movie"]
}

func findTitle(t *testing.T, st *store.Store, name string) store.Title {
	t.Helper()
	res, err := st.Search(context.Background(), name, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("titre %q introuvable", name)
	return store.Title{}
}

func TestRules(t *testing.T) {
	rules, err := ParseRules("# commentaire\nVOSTFR|VOST=VOSTFR\n\n4K.*DOLBY=Dolby Vision\nMULTI = MULTI")
	if err != nil || len(rules) != 3 {
		t.Fatalf("règles = %v, %v", rules, err)
	}
	if got := Labels(rules, "|FR| 4K DOLBY VISION vost multi"); !reflect.DeepEqual(got, []string{"VOSTFR", "Dolby Vision", "MULTI"}) {
		t.Errorf("Labels = %v", got)
	}
	for _, bad := range []string{"sans signe égal", "(=X", "=X"} {
		if _, err := ParseRules(bad); err == nil {
			t.Errorf("règle %q acceptée", bad)
		}
	}
}

func TestYearFromName(t *testing.T) {
	for raw, want := range map[string]int{"FR | 10 Cloverfield Lane (2016)": 2016, "Hurlevent [2026] 4K": 2026, "Blade Runner 2049": 0, "1917": 0} {
		if got := YearFromName(raw); got != want {
			t.Errorf("YearFromName(%q) = %d, attendu %d", raw, got, want)
		}
	}
	g, _ := Group("movie", []source.Item{{Key: 1, Name: "FR | Dune (2021)"}}, nil)
	if len(g) != 1 || g[0].Title.Year != 2021 || g[0].Title.Name != "Dune" || g[0].Title.Ident != "name:dune:2021" {
		t.Errorf("année tirée du nom : %+v", g)
	}
}

// Un tri des catégories retire volontairement la majeure partie du catalogue : pas de garde-fou, les titres partent.
func TestExcludedCategoriesBypassSafeguard(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src := &fakeSource{}
	for i := 1; i <= 200; i++ {
		cat := "|EN| MOVIES"
		if i <= 50 {
			cat = "|FR| FILMS"
		}
		src.movies = append(src.movies, source.Item{Key: int64(i), Name: "Film " + itoa(i), Year: 2000, Poster: "p", Category: cat})
	}
	opts := Options{}
	sy := NewSyncer(st, func() ([]Entry, Options) { return []Entry{{ID: 1, Src: src}}, opts })
	sy.Run(ctx)
	if n := countTitles(t, st); n != 200 {
		t.Fatalf("200 titres attendus, %d", n)
	}
	opts = Options{ExcludeCategories: []string{"|EN| MOVIES"}}
	sy.Run(ctx)
	if n := countTitles(t, st); n != 50 {
		t.Fatalf("seuls les 50 titres FR doivent rester (exclusion volontaire, sans garde-fou) : %d", n)
	}
}

// liveSource ajoute des chaînes à fakeSource.
type liveSource struct {
	fakeSource
	channels []source.Channel
}

func (l *liveSource) Channels(context.Context) ([]source.Channel, error) { return l.channels, nil }

func TestSyncChannels(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src := &liveSource{channels: []source.Channel{
		{Key: 1, Num: 1, Name: "FR | TF1 HD", Category: "FR | GÉNÉRALISTES", Logo: "http://l/tf1.png"},
		{Key: 2, Num: 2, Name: "FR | France 2", Category: "FR | GÉNÉRALISTES"},
		{Key: 3, Num: 3, Name: "UK | BBC One", Category: "UK"},
	}}
	opts := Options{ExcludeCategories: []string{"UK"}}
	sy := NewSyncer(st, func() ([]Entry, Options) { return []Entry{{ID: 1, Src: src}}, opts })
	if !sy.Run(ctx) || sy.Status().Error != "" || sy.Status().Channels != 2 {
		t.Fatalf("synchro : %+v", sy.Status())
	}
	chs, _ := st.Channels(ctx)
	if len(chs) != 2 || chs[0].Name != "TF1 HD" || chs[0].RawName != "FR | TF1 HD" || chs[0].Logo != "http://l/tf1.png" {
		t.Fatalf("chaînes : %+v", chs)
	}
	// Liste vide (panne) : chaînes conservées.
	saved := src.channels
	src.channels = nil
	sy.Run(ctx)
	if chs, _ := st.Channels(ctx); len(chs) != 2 || len(sy.Status().Warnings) == 0 {
		t.Fatalf("liste vide : %d chaînes, %v", len(chs), sy.Status().Warnings)
	}
	// Catégorie exclue après coup : ses chaînes partent tout de suite.
	src.channels = saved
	opts.ExcludeCategories = []string{"FR | GÉNÉRALISTES"}
	sy.Run(ctx)
	if chs, _ := st.Channels(ctx); len(chs) != 1 || chs[0].Key != 3 {
		t.Fatalf("après exclusion : %+v", chs)
	}
}

// fakeGuideSource ajoute un guide des programmes à liveSource.
type fakeGuideSource struct {
	liveSource
	chans map[string][]string
	progs []source.Programme
	reads int
}

func (g *fakeGuideSource) Guide(_ context.Context, h source.GuideHandler) error {
	g.reads++
	for id, names := range g.chans {
		h.Channel(id, names)
	}
	for _, p := range g.progs {
		if err := h.Programme(p); err != nil {
			return err
		}
	}
	return nil
}

func TestSyncGuide(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now().Truncate(time.Minute)
	src := &fakeGuideSource{liveSource: liveSource{channels: []source.Channel{{Key: 1, Name: "TF1", EPGID: "TF1.fr", Category: "FR"}}}}
	src.progs = []source.Programme{
		{Channel: "tf1.fr", Start: now.Add(-30 * time.Minute), Stop: now.Add(30 * time.Minute), Title: "En cours"},
		{Channel: "TF1.fr", Start: now.Add(30 * time.Minute), Stop: now.Add(90 * time.Minute), Title: "Ensuite"},
		{Channel: "TF1.fr", Start: now.Add(90 * time.Minute), Stop: now.Add(2 * time.Hour), Title: "Plus tard"},
		{Channel: "TF1.fr", Start: now.Add(-10 * time.Hour), Stop: now.Add(-9 * time.Hour), Title: "Trop ancien"},
		{Channel: "Autre.fr", Start: now, Stop: now.Add(time.Hour), Title: "Chaîne non importée"},
	}
	sy := NewSyncer(st, func() ([]Entry, Options) { return []Entry{{ID: 1, Src: src}}, Options{} })
	if !sy.Run(ctx) || sy.Status().Programmes != 3 {
		t.Fatalf("synchro : %+v", sy.Status())
	}
	nn, err := st.NowNext(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if p := nn["tf1.fr"]; len(p) != 2 || p[0].Title != "En cours" || p[1].Title != "Ensuite" {
		t.Fatalf("en ce moment / ensuite : %+v", nn)
	}
	// Grille : émissions qui chevauchent la période demandée.
	sched, err := st.Schedule(ctx, []string{"tf1.fr", "absente"}, now.Add(45*time.Minute), now.Add(100*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if p := sched["tf1.fr"]; len(p) != 2 || p[0].Title != "Ensuite" || p[1].Title != "Plus tard" || len(sched["absente"]) != 0 {
		t.Fatalf("grille : %+v", sched)
	}
	// Synchro suivante : le guide n'est pas relu avant 12 h.
	sy.Run(ctx)
	if src.reads != 1 {
		t.Fatalf("guide relu %d fois", src.reads)
	}
}

// Guide externe : chaînes rapprochées par leur nom quand les identifiants ne correspondent pas.
func TestGuideMatchByName(t *testing.T) {
	chs := []store.Channel{
		{Key: 1, Name: "TF1 HD", EPGID: "tf1.fr"},
		{Key: 2, Name: "France 2 FHD", EPGID: "inconnu.fr"},
		{Key: 3, Name: "Arte"},
	}
	m := newGuideMatcher(chs)
	m.channel("TF1.fr", []string{"TF1"})
	m.channel("C4.api.telerama.fr", []string{"France 2"})
	m.channel("C111.api.telerama.fr", []string{"ARTE", "Arte HD"})
	m.channel("C1.api.telerama.fr", []string{"TF1"}) // TF1 déjà trouvée par son identifiant : pas de doublon
	cases := map[string][]string{
		"TF1.fr": {"tf1.fr"}, "C4.api.telerama.fr": {"inconnu.fr"}, "C111.api.telerama.fr": {"ch:3"}, "C1.api.telerama.fr": nil, "autre": nil,
	}
	for id, want := range cases {
		if got := m.keys(id); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s : %v, attendu %v", id, got, want)
		}
	}
}

func TestSeparatorChannel(t *testing.T) {
	for name, want := range map[string]bool{
		"▼●★ --- |FR| TNT FRANCE ---": true,
		"##### SPORT #####":           true,
		"===== CINÉMA =====":          true,
		"★ FRANCE ★":                  true,
		"|FR| TF1 HD":                 false,
		"FR | France 2 FHD":           false,
		"TF1 - HD":                    false,
		"beIN Sports 1":               false,
		"M6 *4K*":                     false,
	} {
		if got := separatorChannel(name); got != want {
			t.Errorf("%q : %v, attendu %v", name, got, want)
		}
	}
}
