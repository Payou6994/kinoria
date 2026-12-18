package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"kinoria/internal/app"
	"kinoria/internal/store"
)

// #289: an episode the provider adds to a followed series appears in the "New episodes" row until it is watched.
func TestNewEpisodes(t *testing.T) {
	ctx := context.Background()
	base := fakeXtream(t)
	defer base.Close()
	// The provider publishes episode 9003 once "added" is set: the series' last_modified moves forward.
	var added atomic.Bool
	target, _ := url.Parse(base.URL)
	proxy := httputil.NewSingleHostReverseProxy(target)
	later := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	prov := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if added.Load() && r.URL.Path == "/player_api.php" {
			switch {
			case q.Get("action") == "get_series":
				w.Write([]byte(`[{"series_id":500,"name":"FR | Série Test","category_id":"9","cover":"c.jpg","releaseDate":"2010-01-01","last_modified":"` + later + `"}]`))
				return
			case q.Get("action") == "get_series_info" && q.Get("series_id") == "500":
				w.Write([]byte(`{"info":{"name":"Série Test"},"episodes":{"1":[{"id":"9001","episode_num":1,"title":"Pilote","container_extension":"mp4","info":{"duration_secs":1500}},{"id":"9002","episode_num":2,"title":"Suite","container_extension":"mp4"},{"id":"9003","episode_num":3,"title":"Inédit","container_extension":"mp4","info":{"duration_secs":1500}}]}}`))
				return
			}
		}
		proxy.ServeHTTP(w, r)
	}))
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
	h, s := build(st, a, fstest.MapFS{"index.html": {Data: []byte("x")}})
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := newClient(t, srv)
	if code, body := c.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`); code != 201 {
		t.Fatalf("setup: %d %s", code, body)
	}
	for _, name := range []string{"Moi", "Autre"} {
		if code, body := c.do("POST", "/api/profiles", `{"name":"`+name+`"}`); code != 201 {
			t.Fatalf("profile: %d %s", code, body)
		}
	}
	series := titleID(t, st, "Série Test")
	// Profile 1 follows the series (episode 1 watched); profile 2 does not.
	if code, body := c.do("GET", fmt.Sprintf("/api/titles/%d/episodes", series), ""); code != 200 {
		t.Fatalf("episodes: %d %s", code, body)
	}
	if code, b := c.do("PUT", fmt.Sprintf("/api/profiles/1/progress/%d", series), `{"episode":9001,"position":1500,"duration":1500}`); code != 204 {
		t.Fatalf("progress: %d %s", code, b)
	}
	row := func(pid int) string {
		t.Helper()
		code, body := c.do("GET", fmt.Sprintf("/api/profiles/%d/new-episodes", pid), "")
		if code != 200 {
			t.Fatalf("new episodes: %d %s", code, body)
		}
		return body
	}
	if body := row(1); strings.TrimSpace(body) != "[]" {
		t.Fatalf("nothing new yet: %s", body)
	}

	// Nothing changed at the provider: no series to read again.
	if ids, _ := st.StaleFollowedSeries(ctx, 10); len(ids) != 0 {
		t.Fatalf("unchanged series read again: %v", ids)
	}
	added.Store(true)
	if !a.Syncer.Run(ctx) {
		t.Fatalf("sync: %+v", a.Syncer.Status())
	}
	if ids, _ := st.StaleFollowedSeries(ctx, 10); len(ids) != 1 || ids[0].ID != series {
		t.Fatalf("changed series not found: %v", ids)
	}
	s.refreshFollowed(ctx)
	if ids, _ := st.StaleFollowedSeries(ctx, 10); len(ids) != 0 {
		t.Fatalf("series still stale after reading it again: %v", ids)
	}
	body := row(1)
	if !strings.Contains(body, `"id":9003`) || !strings.Contains(body, `"count":1`) || strings.Contains(body, `"id":9002`) {
		t.Fatalf("new episode missing: %s", body)
	}
	if body := row(2); strings.TrimSpace(body) != "[]" {
		t.Fatalf("series not followed by profile 2: %s", body)
	}
	// Watched: it leaves the row.
	if code, b := c.do("PUT", fmt.Sprintf("/api/profiles/1/progress/%d", series), `{"episode":9003,"position":1500,"duration":1500}`); code != 204 {
		t.Fatalf("progress: %d %s", code, b)
	}
	if body := row(1); strings.TrimSpace(body) != "[]" {
		t.Fatalf("watched episode still new: %s", body)
	}
	if code, _ := newClient(t, srv).do("GET", "/api/profiles/1/new-episodes", ""); code != 401 {
		t.Fatalf("without a session: %d", code)
	}
}
