package api

import (
	"context"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"kinoria/internal/app"
	"kinoria/internal/store"
)

// Reprise de lecture : positions par profil, rangée « Reprendre » (film commencé, épisode suivant d'une série).
func TestContinueWatching(t *testing.T) {
	ctx := context.Background()
	prov := fakeXtream(t)
	defer prov.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := app.New(ctx, st, app.Settings{XtreamURL: prov.URL, XtreamUser: "u", XtreamPassword: "p", SyncInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if !a.Syncer.Run(ctx) {
		t.Fatalf("synchro : %+v", a.Syncer.Status())
	}
	srv := httptest.NewServer(New(st, a, fstest.MapFS{"index.html": {Data: []byte("x")}}))
	defer srv.Close()
	c := newClient(t, srv)
	if code, body := c.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`); code != 201 {
		t.Fatalf("setup : %d %s", code, body)
	}
	if code, body := c.do("POST", "/api/profiles", `{"name":"Moi"}`); code != 201 {
		t.Fatalf("profil : %d %s", code, body)
	}
	movie, series := titleID(t, st, "Film Test"), titleID(t, st, "Série Test")
	put := func(id int64, body string, want int) {
		t.Helper()
		if code, b := c.do("PUT", fmt.Sprintf("/api/profiles/1/progress/%d", id), body); code != want {
			t.Fatalf("progression %d %s : %d %s", id, body, code, b)
		}
	}

	put(movie, `{"position":600.4,"duration":5400}`, 204)
	put(movie, `{"episode":9001,"position":10,"duration":20}`, 400) // un film n'a pas d'épisode
	put(series, `{"position":10,"duration":20}`, 400)               // une série en a un
	if code, body := c.do("GET", fmt.Sprintf("/api/titles/%d/episodes", series), ""); code != 200 {
		t.Fatalf("épisodes : %d %s", code, body)
	}
	put(series, `{"episode":9001,"position":1490,"duration":1500}`, 204)

	code, body := c.do("GET", "/api/profiles/1/continue", "")
	if code != 200 || !strings.Contains(body, `"position":600`) || !strings.Contains(body, `"id":9002`) || strings.Contains(body, `"id":9001`) {
		t.Fatalf("reprendre : %d %s", code, body)
	}
	// L'épisode 9002 est le dernier : une fois vu, la série sort de « Reprendre ».
	put(series, `{"episode":9002,"position":1500,"duration":1500}`, 204)
	if _, body := c.do("GET", "/api/profiles/1/continue", ""); strings.Contains(body, "Série Test") {
		t.Fatalf("série finie encore proposée : %s", body)
	}
	if code, body := c.do("GET", fmt.Sprintf("/api/profiles/1/progress/%d", series), ""); code != 200 || !strings.Contains(body, `"episode":"9002"`) || !strings.Contains(body, `"finished":true`) {
		t.Fatalf("progression de la série : %d %s", code, body)
	}
	// Retrait manuel, et profil d'un autre compte inaccessible.
	if code, _ := c.do("DELETE", fmt.Sprintf("/api/profiles/1/progress/%d", movie), ""); code != 204 {
		t.Fatalf("retrait : %d", code)
	}
	if _, body := c.do("GET", "/api/profiles/1/continue", ""); body != "[]\n" && body != "[]" {
		t.Fatalf("rangée vide attendue : %q", body)
	}
	if code, _ := newClient(t, srv).do("GET", "/api/profiles/1/continue", ""); code != 401 {
		t.Fatalf("sans session : %d", code)
	}
}

// Vu / pas vu : film, épisode, saison et série entière ; marqueurs et effet sur « Reprendre ».
func TestWatched(t *testing.T) {
	ctx := context.Background()
	prov := fakeXtream(t)
	defer prov.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := app.New(ctx, st, app.Settings{XtreamURL: prov.URL, XtreamUser: "u", XtreamPassword: "p", SyncInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if !a.Syncer.Run(ctx) {
		t.Fatalf("synchro : %+v", a.Syncer.Status())
	}
	srv := httptest.NewServer(New(st, a, fstest.MapFS{"index.html": {Data: []byte("x")}}))
	defer srv.Close()
	c := newClient(t, srv)
	c.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`)
	if code, body := c.do("POST", "/api/profiles", `{"name":"Moi"}`); code != 201 {
		t.Fatalf("profil : %d %s", code, body)
	}
	movie, series := titleID(t, st, "Film Test"), titleID(t, st, "Série Test")
	do := func(method, path string, want int) string {
		t.Helper()
		code, body := c.do(method, path, "")
		if code != want {
			t.Fatalf("%s %s : %d %s", method, path, code, body)
		}
		return body
	}
	watched := func() string { return do("GET", "/api/profiles/1/watched", 200) }

	// Série dont les épisodes ne sont pas encore en cache : refus explicite.
	do("PUT", fmt.Sprintf("/api/profiles/1/watched/%d", series), 409)
	do("GET", fmt.Sprintf("/api/titles/%d/episodes", series), 200)

	// Film commencé puis marqué vu : il sort de « Reprendre » et porte le marqueur.
	do("PUT", fmt.Sprintf("/api/profiles/1/progress/%d", movie), 400) // corps manquant
	c.do("PUT", fmt.Sprintf("/api/profiles/1/progress/%d", movie), `{"position":600,"duration":5400}`)
	do("PUT", fmt.Sprintf("/api/profiles/1/watched/%d", movie), 204)
	if w := watched(); w != fmt.Sprintf("[%d]\n", movie) {
		t.Fatalf("film vu : %q", w)
	}
	if body := do("GET", "/api/profiles/1/continue", 200); strings.Contains(body, "Film Test") {
		t.Fatalf("film vu encore dans Reprendre : %s", body)
	}

	// Un épisode sur deux : la série n'est pas vue, « Reprendre » propose l'épisode suivant.
	do("PUT", fmt.Sprintf("/api/profiles/1/watched/%d?episode=9001", series), 204)
	if w := watched(); strings.Contains(w, fmt.Sprint(series)) {
		t.Fatalf("série à moitié vue marquée : %q", w)
	}
	if body := do("GET", "/api/profiles/1/continue", 200); !strings.Contains(body, `"id":9002`) {
		t.Fatalf("épisode suivant attendu : %s", body)
	}
	// Toute la saison 1 : la série est vue et sort de « Reprendre ».
	do("PUT", fmt.Sprintf("/api/profiles/1/watched/%d?season=1", series), 204)
	if w := watched(); !strings.Contains(w, fmt.Sprint(series)) {
		t.Fatalf("série vue attendue : %q", w)
	}
	if body := do("GET", "/api/profiles/1/continue", 200); body != "[]\n" {
		t.Fatalf("rangée vide attendue : %s", body)
	}
	// Pas vu : un épisode, puis la série entière, puis le film.
	do("DELETE", fmt.Sprintf("/api/profiles/1/watched/%d?episode=9002", series), 204)
	if w := watched(); strings.Contains(w, fmt.Sprint(series)) {
		t.Fatalf("série plus entièrement vue : %q", w)
	}
	do("DELETE", fmt.Sprintf("/api/profiles/1/watched/%d", series), 204)
	do("DELETE", fmt.Sprintf("/api/profiles/1/watched/%d", movie), 204)
	if w := watched(); w != "[]\n" {
		t.Fatalf("plus rien de vu : %q", w)
	}
	do("PUT", fmt.Sprintf("/api/profiles/1/watched/%d?episode=1", series), 409)
}
