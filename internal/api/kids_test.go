package api

import (
	"context"
	"encoding/json"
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

func TestKidsChannels(t *testing.T) {
	v := viewer{maxAge: 10, denied: map[string]bool{}}
	for _, c := range []store.Channel{{Name: "GULLI", Category: "FRANCE HD"}, {Name: "Disney Junior", Category: "x"}, {Name: "X", Category: "ⓘTV ║ KIDS"}} {
		if !v.allowsChannel(c) {
			t.Errorf("kids channel refused: %+v", c)
		}
	}
	for _, c := range []store.Channel{{Name: "TF1 FHD", Category: "ⓘTV ║ FRANCE FHD"}, {Name: "RMC Sport 1", Category: "SPORTS FR"},
		{Name: "MARIÉS DEUX ENFANTS TV", Category: "ⓘTV ║ SÉRIES FR"}, {Name: "DISNEYPLUS EVENTS 1 HD", Category: "ⓘTV ║ SPORTS FR"}} {
		if v.allowsChannel(c) {
			t.Errorf("adult channel allowed: %+v", c)
		}
	}
	if (viewer{denied: map[string]bool{}}).allowsChannel(store.Channel{Name: "TF1 FHD"}) != true {
		t.Error("adult profile: channel refused")
	}
}

// The kids profile is kept by the server in the session (ticket #154): no header to send or to drop, leaving it needs
// the account password, the administration is refused.
func TestKidsProfileServerSide(t *testing.T) {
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

	c := newClient(t, srv)
	c.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`)
	_, body := c.do("POST", "/api/profiles", `{"name":"Adulte","lang":"fr"}`)
	var adult, kid struct{ ID int64 }
	_ = json.Unmarshal([]byte(body), &adult)
	_, body = c.do("POST", "/api/profiles", `{"name":"Léo","lang":"fr","maxAge":6}`)
	_ = json.Unmarshal([]byte(body), &kid)
	if adult.ID == 0 || kid.ID == 0 {
		t.Fatalf("profiles not created: %s", body)
	}

	code, body := c.do("PUT", "/api/me/profile", fmt.Sprintf(`{"id":%d}`, kid.ID))
	expect(t, "kids profile chosen", code, http.StatusNoContent, body)
	code, body = c.do("GET", "/api/me", "")
	if code != http.StatusOK || !strings.Contains(body, fmt.Sprintf(`"profile":%d`, kid.ID)) {
		t.Fatalf("profile missing from /api/me: %s", body)
	}
	// No header at all: the catalogue is still the kids one.
	if _, body = c.do("GET", "/api/search?q=test", ""); strings.Contains(body, "Film Test") {
		t.Fatalf("adult title visible from the kids profile: %s", body)
	}
	code, _ = c.do("GET", "/api/admin/users", "")
	expect(t, "administration from the kids profile", code, http.StatusForbidden, "")

	// Leaving it: refused without the password, for another profile or for the profile choice.
	code, _ = c.do("PUT", "/api/me/profile", fmt.Sprintf(`{"id":%d}`, adult.ID))
	expect(t, "leaving without password", code, http.StatusForbidden, "")
	code, _ = c.do("PUT", "/api/me/profile", `{"id":0}`)
	expect(t, "profile choice without password", code, http.StatusForbidden, "")
	code, body = c.do("PUT", "/api/me/profile", fmt.Sprintf(`{"id":%d,"password":"motdepasse1"}`, adult.ID))
	expect(t, "leaving with the password", code, http.StatusNoContent, body)
	if _, body = c.do("GET", "/api/search?q=test", ""); !strings.Contains(body, "Film Test") {
		t.Fatalf("adult profile: title missing: %s", body)
	}
	// A profile of nobody (or of another account) cannot be chosen.
	code, _ = c.do("PUT", "/api/me/profile", `{"id":999999}`)
	expect(t, "unknown profile", code, http.StatusNotFound, "")
}
