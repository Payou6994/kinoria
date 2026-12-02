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

// Resume playback: positions per profile, "Continue watching" row (movie started, next episode of a series).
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
		t.Fatalf("sync: %+v", a.Syncer.Status())
	}
	srv := httptest.NewServer(New(st, a, fstest.MapFS{"index.html": {Data: []byte("x")}}))
	defer srv.Close()
	c := newClient(t, srv)
	if code, body := c.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`); code != 201 {
		t.Fatalf("setup: %d %s", code, body)
	}
	if code, body := c.do("POST", "/api/profiles", `{"name":"Moi"}`); code != 201 {
		t.Fatalf("profile: %d %s", code, body)
	}
	movie, series := titleID(t, st, "Film Test"), titleID(t, st, "Série Test")
	put := func(id int64, body string, want int) {
		t.Helper()
		if code, b := c.do("PUT", fmt.Sprintf("/api/profiles/1/progress/%d", id), body); code != want {
			t.Fatalf("progress %d %s: %d %s", id, body, code, b)
		}
	}

	put(movie, `{"position":600.4,"duration":5400}`, 204)
	put(movie, `{"episode":9001,"position":10,"duration":20}`, 400) // a movie has no episode
	put(series, `{"position":10,"duration":20}`, 400)               // a series has one
	if code, body := c.do("GET", fmt.Sprintf("/api/titles/%d/episodes", series), ""); code != 200 {
		t.Fatalf("episodes: %d %s", code, body)
	}
	put(series, `{"episode":9001,"position":1490,"duration":1500}`, 204)

	code, body := c.do("GET", "/api/profiles/1/continue", "")
	if code != 200 || !strings.Contains(body, `"position":600`) || !strings.Contains(body, `"id":9002`) || strings.Contains(body, `"id":9001`) {
		t.Fatalf("continue watching: %d %s", code, body)
	}
	// Episode 9002 is the last one: once watched, the series leaves "Continue watching".
	put(series, `{"episode":9002,"position":1500,"duration":1500}`, 204)
	if _, body := c.do("GET", "/api/profiles/1/continue", ""); strings.Contains(body, "Série Test") {
		t.Fatalf("finished series still offered: %s", body)
	}
	if code, body := c.do("GET", fmt.Sprintf("/api/profiles/1/progress/%d", series), ""); code != 200 || !strings.Contains(body, `"episode":"9002"`) || !strings.Contains(body, `"finished":true`) {
		t.Fatalf("series progress: %d %s", code, body)
	}
	// Manual removal, and another account's profile is out of reach.
	if code, _ := c.do("DELETE", fmt.Sprintf("/api/profiles/1/progress/%d", movie), ""); code != 204 {
		t.Fatalf("removal: %d", code)
	}
	if _, body := c.do("GET", "/api/profiles/1/continue", ""); body != "[]\n" && body != "[]" {
		t.Fatalf("empty row expected: %q", body)
	}
	if code, _ := newClient(t, srv).do("GET", "/api/profiles/1/continue", ""); code != 401 {
		t.Fatalf("without a session: %d", code)
	}
}

// Watched / unwatched: movie, episode, season and whole series; markers and effect on "Continue watching".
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
		t.Fatalf("sync: %+v", a.Syncer.Status())
	}
	srv := httptest.NewServer(New(st, a, fstest.MapFS{"index.html": {Data: []byte("x")}}))
	defer srv.Close()
	c := newClient(t, srv)
	c.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`)
	if code, body := c.do("POST", "/api/profiles", `{"name":"Moi"}`); code != 201 {
		t.Fatalf("profile: %d %s", code, body)
	}
	movie, series := titleID(t, st, "Film Test"), titleID(t, st, "Série Test")
	do := func(method, path string, want int) string {
		t.Helper()
		code, body := c.do(method, path, "")
		if code != want {
			t.Fatalf("%s %s: %d %s", method, path, code, body)
		}
		return body
	}
	watched := func() string { return do("GET", "/api/profiles/1/watched", 200) }

	// Series whose episodes are not cached yet: explicit refusal.
	do("PUT", fmt.Sprintf("/api/profiles/1/watched/%d", series), 409)
	do("GET", fmt.Sprintf("/api/titles/%d/episodes", series), 200)

	// Movie started then marked watched: it leaves "Continue watching" and carries the marker.
	do("PUT", fmt.Sprintf("/api/profiles/1/progress/%d", movie), 400) // missing body
	c.do("PUT", fmt.Sprintf("/api/profiles/1/progress/%d", movie), `{"position":600,"duration":5400}`)
	do("PUT", fmt.Sprintf("/api/profiles/1/watched/%d", movie), 204)
	if w := watched(); w != fmt.Sprintf("[%d]\n", movie) {
		t.Fatalf("movie watched: %q", w)
	}
	if body := do("GET", "/api/profiles/1/continue", 200); strings.Contains(body, "Film Test") {
		t.Fatalf("watched movie still in Continue watching: %s", body)
	}

	// One episode out of two: the series is not watched, "Continue watching" offers the next episode.
	do("PUT", fmt.Sprintf("/api/profiles/1/watched/%d?episode=9001", series), 204)
	if w := watched(); strings.Contains(w, fmt.Sprint(series)) {
		t.Fatalf("half-watched series marked: %q", w)
	}
	if body := do("GET", "/api/profiles/1/continue", 200); !strings.Contains(body, `"id":9002`) {
		t.Fatalf("next episode expected: %s", body)
	}
	// The whole season 1: the series is watched and leaves "Continue watching".
	do("PUT", fmt.Sprintf("/api/profiles/1/watched/%d?season=1", series), 204)
	if w := watched(); !strings.Contains(w, fmt.Sprint(series)) {
		t.Fatalf("watched series expected: %q", w)
	}
	if body := do("GET", "/api/profiles/1/continue", 200); body != "[]\n" {
		t.Fatalf("empty row expected: %s", body)
	}
	// Unwatched: one episode, then the whole series, then the movie.
	do("DELETE", fmt.Sprintf("/api/profiles/1/watched/%d?episode=9002", series), 204)
	if w := watched(); strings.Contains(w, fmt.Sprint(series)) {
		t.Fatalf("series no longer fully watched: %q", w)
	}
	do("DELETE", fmt.Sprintf("/api/profiles/1/watched/%d", series), 204)
	do("DELETE", fmt.Sprintf("/api/profiles/1/watched/%d", movie), 204)
	if w := watched(); w != "[]\n" {
		t.Fatalf("nothing watched any more: %q", w)
	}
	do("PUT", fmt.Sprintf("/api/profiles/1/watched/%d?episode=1", series), 409)
}
