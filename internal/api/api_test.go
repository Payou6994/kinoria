package api

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"kinoria/internal/app"
	"kinoria/internal/store"
)

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	a, err := app.New(context.Background(), st, app.Settings{XtreamURL: "http://fournisseur:8080", XtreamUser: "u", XtreamPassword: "secret-xtream", TMDBKey: "secret-tmdb"})
	if err != nil {
		t.Fatal(err)
	}
	web := fstest.MapFS{"index.html": {Data: []byte("<html></html>")}}
	srv := httptest.NewServer(New(st, a, web))
	t.Cleanup(srv.Close)
	return srv
}

type client struct {
	t   *testing.T
	c   *http.Client
	url string
}

func newClient(t *testing.T, srv *httptest.Server) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, c: &http.Client{Jar: jar}, url: srv.URL}
}

func (c *client) do(method, path, body string) (int, string) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.url+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func expect(t *testing.T, what string, code, want int, body string) {
	t.Helper()
	if code != want {
		t.Fatalf("%s : HTTP %d (attendu %d) %s", what, code, want, body)
	}
}

func TestAuthFlow(t *testing.T) {
	srv := newTestServer(t)
	admin := newClient(t, srv)

	code, body := admin.do("GET", "/api/home", "")
	expect(t, "catalogue sans session", code, 401, body)
	code, body = admin.do("GET", "/api/setup", "")
	expect(t, "état setup", code, 200, body)
	if !strings.Contains(body, `"needed":true`) {
		t.Fatalf("setup attendu : %s", body)
	}
	code, body = admin.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`)
	expect(t, "setup", code, 201, body)
	code, body = newClient(t, srv).do("POST", "/api/setup", `{"username":"pirate","password":"motdepasse1"}`)
	expect(t, "second setup", code, 409, body)

	code, body = admin.do("GET", "/api/me", "")
	expect(t, "me", code, 200, body)
	code, body = admin.do("GET", "/api/admin/settings", "")
	expect(t, "réglages", code, 200, body)
	if strings.Contains(body, "secret") || !strings.Contains(body, `"xtreamPasswordSet":true`) {
		t.Fatalf("les secrets ne doivent pas sortir : %s", body)
	}
	code, body = admin.do("PUT", "/api/admin/settings", `{"xtreamUrl":"pas une url","xtreamUser":"u","tmdbLanguage":"fr-FR","syncIntervalMinutes":360}`)
	expect(t, "URL invalide", code, 400, body)
	// Autre serveur sans mot de passe : le mot de passe enregistré n'y part pas.
	code, body = admin.do("PUT", "/api/admin/settings", `{"xtreamUrl":"http://autre:8080/","xtreamUser":"u","tmdbLanguage":"fr-FR","syncIntervalMinutes":360}`)
	expect(t, "autre serveur sans mot de passe", code, 400, body)
	code, body = admin.do("POST", "/api/admin/test/xtream", `{"url":"http://autre:8080","user":"u","password":""}`)
	if strings.Contains(body, `"ok":true`) || !strings.Contains(body, "mot de passe") {
		t.Fatalf("test d'un autre serveur avec le mot de passe enregistré : %d %s", code, body)
	}
	code, body = admin.do("PUT", "/api/admin/settings", `{"xtreamUrl":"http://autre:8080/","xtreamUser":"u","xtreamPassword":"nouveau","tmdbLanguage":"fr-FR","syncIntervalMinutes":360,"excludeGenres":["Talk"]}`)
	expect(t, "réglages valides", code, 200, body)
	if !strings.Contains(body, `"xtreamUrl":"http://autre:8080"`) || !strings.Contains(body, `"tmdbKeySet":true`) {
		t.Fatalf("secret effacé ou URL non normalisée : %s", body)
	}

	code, body = admin.do("POST", "/api/admin/users", `{"username":"bob","password":"motdepasse2"}`)
	expect(t, "création compte", code, 201, body)
	bob := newClient(t, srv)
	code, body = bob.do("POST", "/api/login", `{"username":"bob","password":"faux"}`)
	expect(t, "mauvais mot de passe", code, 401, body)
	code, body = bob.do("POST", "/api/login", `{"username":"bob","password":"motdepasse2"}`)
	expect(t, "connexion", code, 200, body)
	code, body = bob.do("GET", "/api/admin/settings", "")
	expect(t, "admin interdit", code, 403, body)

	code, body = admin.do("POST", "/api/profiles", `{"name":"Jérémy"}`)
	expect(t, "profil admin", code, 201, body)
	code, body = bob.do("GET", "/api/profiles/1/list/ids", "")
	expect(t, "profil d'un autre compte", code, 404, body)
	code, body = bob.do("GET", "/api/profiles", "")
	if code != 200 || strings.Contains(body, "Jérémy") {
		t.Fatalf("profils d'un autre compte visibles : %d %s", code, body)
	}

	req, _ := http.NewRequest("POST", srv.URL+"/api/logout", nil)
	req.Header.Set("Origin", "https://evil.example")
	resp, err := admin.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	expect(t, "origine étrangère", resp.StatusCode, 403, "")

	for range 5 {
		bob.do("POST", "/api/login", `{"username":"bob","password":"faux"}`)
	}
	code, body = bob.do("POST", "/api/login", `{"username":"bob","password":"motdepasse2"}`)
	expect(t, "blocage après échecs", code, 429, body)

	code, body = admin.do("POST", "/api/logout", "")
	expect(t, "déconnexion", code, 204, body)
	code, body = admin.do("GET", "/api/me", "")
	expect(t, "après déconnexion", code, 401, body)
}

// Titres des rangées et des grilles allégés : ni distribution, ni réalisateurs, ni résumé.
func TestLightTitles(t *testing.T) {
	items := []store.Title{{Name: "A", Description: "résumé", Cast: []string{"X"}, Directors: []string{"Y"}, Trailer: "abc", Genres: "Drame"}}
	light(items)
	if items[0].Description != "" || items[0].Cast != nil || items[0].Directors != nil || items[0].Trailer != "abc" || items[0].Genres != "Drame" {
		t.Fatalf("titre allégé : %+v", items[0])
	}
}
