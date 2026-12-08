package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"kinoria/internal/app"
	"kinoria/internal/store"
)

// Ticket #230: a profile's app password signs a third-party player in to the Xtream Codes output; revoked, it no
// longer does; it never opens another account's profile.
func TestXtreamAppPassword(t *testing.T) {
	srv := newTestServer(t)
	admin := newClient(t, srv)
	code, body := admin.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`)
	expect(t, "setup", code, 201, body)
	code, body = admin.do("POST", "/api/profiles", `{"name":"Salon"}`)
	expect(t, "profil", code, 201, body)
	var p struct{ ID int64 }
	_ = json.Unmarshal([]byte(body), &p)
	pid := strconv.FormatInt(p.ID, 10)

	code, body = admin.do("POST", "/api/me/app-passwords/"+pid, "")
	expect(t, "création", code, 200, body)
	var pw struct{ Password string }
	_ = json.Unmarshal([]byte(body), &pw)
	if len(pw.Password) != 16 {
		t.Fatalf("app password %q", pw.Password)
	}
	code, body = admin.do("GET", "/api/me/app-passwords", "")
	expect(t, "liste", code, 200, body)
	if strings.Contains(body, pw.Password) || !strings.Contains(body, `"profileId":`+pid) {
		t.Fatalf("list must name the profile without the password: %s", body)
	}

	player := newClient(t, srv)
	api := "/player_api.php?username=admin&password="
	code, body = player.do("GET", api+pw.Password, "")
	expect(t, "player_api", code, 200, body)
	if !strings.Contains(body, `"auth":1`) {
		t.Fatalf("signed-in player expected: %s", body)
	}
	code, body = player.do("GET", api+pw.Password+"&action=get_vod_categories", "")
	expect(t, "catégories", code, 200, body)
	if code, body = player.do("GET", "/player_api.php?username=admin&password=motdepasse1", ""); !strings.Contains(body, `"auth":0`) {
		t.Fatalf("the account password must not open the Xtream output: %d %s", code, body)
	}
	code, _ = player.do("GET", "/movie/admin/mauvais/1.mkv", "")
	expect(t, "flux sans le bon mot de passe", code, 401, "")

	// Another account cannot create a password for this profile.
	code, body = admin.do("POST", "/api/admin/users", `{"username":"autre","password":"motdepasse2"}`)
	expect(t, "compte", code, 201, body)
	other := newClient(t, srv)
	code, body = other.do("POST", "/api/login", `{"username":"autre","password":"motdepasse2"}`)
	expect(t, "connexion", code, 200, body)
	code, body = other.do("POST", "/api/me/app-passwords/"+pid, "")
	expect(t, "profil d'un autre compte", code, 404, body)

	code, body = admin.do("DELETE", "/api/me/app-passwords/"+pid, "")
	expect(t, "retrait", code, 204, body)
	if _, body = player.do("GET", api+pw.Password, ""); !strings.Contains(body, `"auth":0`) {
		t.Fatalf("revoked password still accepted: %s", body)
	}
}

// Ticket #230, end to end: a player lists the movies and a series' episodes through player_api.php, then plays them
// through Kinoria's own streams (original file).
func TestXtreamOutputEndToEnd(t *testing.T) {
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
	code, body := c.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`)
	expect(t, "setup", code, 201, body)
	code, body = c.do("POST", "/api/profiles", `{"name":"Salon"}`)
	expect(t, "profil", code, 201, body)
	var p struct{ ID int64 }
	_ = json.Unmarshal([]byte(body), &p)
	code, body = c.do("POST", fmt.Sprintf("/api/me/app-passwords/%d", p.ID), "")
	expect(t, "mot de passe", code, 200, body)
	var pw struct{ Password string }
	_ = json.Unmarshal([]byte(body), &pw)

	player := newClient(t, srv)
	api := "/player_api.php?username=admin&password=" + pw.Password
	movie, series := titleID(t, st, "Film Test"), titleID(t, st, "Série Test")
	code, body = player.do("GET", api+"&action=get_vod_streams", "")
	if code != 200 || !strings.Contains(body, fmt.Sprintf(`"stream_id":%d`, movie)) || !strings.Contains(body, `"container_extension":"mp4"`) {
		t.Fatalf("get_vod_streams: %d %s", code, body)
	}
	if strings.Contains(body, prov.URL) {
		t.Fatalf("provider address exposed: %s", body)
	}
	code, body = player.do("GET", fmt.Sprintf("%s&action=get_series_info&series_id=%d", api, series), "")
	if code != 200 || !strings.Contains(body, `"id":"9001"`) {
		t.Fatalf("get_series_info: %d %s", code, body)
	}
	// Playback through Kinoria: the HD version of the movie, then the first episode.
	if code, body := player.do("GET", fmt.Sprintf("/movie/admin/%s/%d.mp4", pw.Password, movie), ""); code != 200 || body != "MOVIE101" {
		t.Fatalf("movie stream: %d %q", code, body)
	}
	if code, body := player.do("GET", "/series/admin/"+pw.Password+"/9001.mp4", ""); code != 200 || body != "EPISODE1" {
		t.Fatalf("episode stream: %d %q", code, body)
	}
	if code, body := player.do("GET", "/get.php?username=admin&password="+pw.Password+"&type=m3u_plus", ""); code != 200 ||
		!strings.Contains(body, fmt.Sprintf("/movie/admin/%s/%d.mp4", pw.Password, movie)) {
		t.Fatalf("m3u: %d %s", code, body)
	}
}
