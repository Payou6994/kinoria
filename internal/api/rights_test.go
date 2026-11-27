package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"kinoria/internal/app"
	"kinoria/internal/store"
)

// Un compte restreint ne voit ni ne lit ce qui lui est interdit ; l'administrateur voit tout.
func TestRestrictedAccount(t *testing.T) {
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
	a.Syncer.Run(ctx)
	srv := httptest.NewServer(New(st, a, fstest.MapFS{"index.html": {Data: []byte("x")}}))
	defer srv.Close()

	admin := newClient(t, srv)
	admin.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`)
	code, body := admin.do("POST", "/api/admin/users", `{"username":"enfant","password":"motdepasse1"}`)
	expect(t, "création", code, http.StatusCreated, body)
	kid, err := st.Authenticate(ctx, "enfant", "motdepasse1")
	if err != nil {
		t.Fatal(err)
	}
	film := titleID(t, st, "Film Test")
	serie := titleID(t, st, "Série Test")

	// Séries interdites ; film visible seulement par sa version HD (la 4K est dans une catégorie interdite).
	code, body = admin.do("PUT", fmt.Sprintf("/api/admin/users/%d", kid.ID), `{"rights":{"noSeries":true,"deniedCategories":["FR | 4K UHD"]}}`)
	expect(t, "droits", code, http.StatusNoContent, body)
	c := newClient(t, srv)
	c.do("POST", "/api/login", `{"username":"enfant","password":"motdepasse1"}`)
	code, body = c.do("GET", "/api/me", "")
	if code != http.StatusOK || !strings.Contains(body, `"noSeries":true`) {
		t.Fatalf("droits absents de /api/me : %s", body)
	}
	code, body = c.do("GET", "/api/search?q=test", "")
	if code != http.StatusOK || !strings.Contains(body, "Film Test") || strings.Contains(body, "Série Test") {
		t.Fatalf("recherche filtrée : %d %s", code, body)
	}
	code, _ = c.do("GET", fmt.Sprintf("/api/titles/%d", serie), "")
	expect(t, "série interdite", code, http.StatusNotFound, "")
	code, _ = c.do("GET", fmt.Sprintf("/api/titles/%d/episodes", serie), "")
	expect(t, "épisodes interdits", code, http.StatusNotFound, "")
	code, _ = c.do("GET", fmt.Sprintf("/api/titles/%d", film), "")
	expect(t, "film autorisé", code, http.StatusOK, "")

	// Toutes les catégories du film interdites : le film disparaît aussi.
	admin.do("PUT", fmt.Sprintf("/api/admin/users/%d", kid.ID), `{"rights":{"deniedCategories":["FR | 4K UHD","FR | FILMS HD"]}}`)
	c = newClient(t, srv)
	c.do("POST", "/api/login", `{"username":"enfant","password":"motdepasse1"}`)
	code, _ = c.do("GET", fmt.Sprintf("/api/titles/%d/stream", film), "")
	expect(t, "lecture interdite", code, http.StatusNotFound, "")
	code, body = c.do("GET", "/api/search?q=test", "")
	if code != http.StatusOK || strings.Contains(body, "Film Test") || !strings.Contains(body, "Série Test") {
		t.Fatalf("recherche après interdiction : %s", body)
	}

	// L'administrateur voit tout.
	code, body = admin.do("GET", "/api/search?q=test", "")
	if !strings.Contains(body, "Film Test") || !strings.Contains(body, "Série Test") {
		t.Fatalf("administrateur : %d %s", code, body)
	}
}
