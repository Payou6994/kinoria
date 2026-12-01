package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"kinoria/internal/app"
	"kinoria/internal/store"
)

// Un jeton de lecture ouvre l'adresse de flux pour laquelle il a été demandé, sans cookie, et rien d'autre.
func TestPlayToken(t *testing.T) {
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
	film := titleID(t, st, "Film Test")
	path := fmt.Sprintf("/api/titles/%d/stream", film)

	code, body := admin.do("GET", "/api/play-token?path="+path, "")
	expect(t, "jeton", code, http.StatusOK, body)
	var out struct{ Token string }
	if err := json.Unmarshal([]byte(body), &out); err != nil || len(out.Token) < 32 {
		t.Fatalf("jeton : %s", body)
	}
	get := func(u string) int {
		r, err := http.Get(srv.URL + u)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	if c := get(path + "?t=" + out.Token + "&direct=1"); c == http.StatusUnauthorized {
		t.Errorf("flux avec jeton refusé (%d)", c)
	}
	if c := get(fmt.Sprintf("/api/titles/%d/tracks?t=%s", film, out.Token)); c != http.StatusUnauthorized {
		t.Errorf("autre adresse avec le jeton : %d, attendu 401", c)
	}
	if c := get(path + "?t=faux"); c != http.StatusUnauthorized {
		t.Errorf("jeton inconnu : %d, attendu 401", c)
	}
	code, _ = admin.do("GET", "/api/play-token?path=/api/me", "")
	expect(t, "jeton pour une autre adresse", code, http.StatusBadRequest, "")
}
