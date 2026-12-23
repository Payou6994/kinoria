package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"kinoria/internal/app"
	"kinoria/internal/store"
)

// syncedServer: a server with the fake provider's catalogue and its administrator signed in.
func syncedServer(t *testing.T) (*Server, *store.Store, *httptest.Server, *client) {
	t.Helper()
	ctx := context.Background()
	prov := fakeXtream(t)
	t.Cleanup(prov.Close)
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	a, err := app.New(ctx, st, app.Settings{XtreamURL: prov.URL, XtreamUser: "u", XtreamPassword: "p", SyncInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if !a.Syncer.Run(ctx) {
		t.Fatalf("sync: %+v", a.Syncer.Status())
	}
	h, s := build(st, a, fstest.MapFS{"index.html": {Data: []byte("x")}})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	admin := newClient(t, srv)
	code, body := admin.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`)
	expect(t, "setup", code, http.StatusCreated, body)
	return s, st, srv, admin
}

// denied creates an account that may not see these categories and signs it in.
func denied(t *testing.T, st *store.Store, srv *httptest.Server, admin *client, categories ...string) (*client, *store.User) {
	t.Helper()
	code, body := admin.do("POST", "/api/admin/users", `{"username":"restreint","password":"motdepasse1"}`)
	expect(t, "account", code, http.StatusCreated, body)
	u, err := st.Authenticate(context.Background(), "restreint", "motdepasse1")
	if err != nil {
		t.Fatal(err)
	}
	cats, _ := json.Marshal(categories)
	code, body = admin.do("PUT", fmt.Sprintf("/api/admin/users/%d", u.ID), `{"rights":{"deniedCategories":`+string(cats)+`}}`)
	expect(t, "rights", code, http.StatusNoContent, body)
	c := newClient(t, srv)
	code, body = c.do("POST", "/api/login", `{"username":"restreint","password":"motdepasse1"}`)
	expect(t, "sign-in", code, http.StatusOK, body)
	u, _ = st.User(context.Background(), u.ID)
	return c, u
}

func appPassword(t *testing.T, st *store.Store, uid int64) string {
	t.Helper()
	ps, err := st.Profiles(context.Background(), uid)
	if err != nil || len(ps) == 0 {
		t.Fatalf("profiles: %v %v", ps, err)
	}
	pw, err := st.CreateAppPassword(context.Background(), uid, ps[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	return pw
}

// Attempts sent together are limited like attempts sent one after the other.
func TestParallelLoginAttemptsLimited(t *testing.T) {
	srv := newTestServer(t)
	admin := newClient(t, srv)
	admin.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`)
	var mu sync.Mutex
	codes := map[int]int{}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := http.Post(srv.URL+"/api/login", "application/json", strings.NewReader(`{"username":"admin","password":"faux`+strconv.Itoa(i)+`"}`))
			if err != nil {
				return
			}
			resp.Body.Close()
			mu.Lock()
			codes[resp.StatusCode]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if codes[http.StatusUnauthorized] != 5 || codes[http.StatusTooManyRequests] != 7 {
		t.Fatalf("answers %v, want 5 × 401 and 7 × 429", codes)
	}
}

// A flood of made-up names neither erases the count of a real account nor keeps their (long) names in memory.
func TestLimiterFlood(t *testing.T) {
	l := limiter{fail: map[string]*attempts{}}
	for range 4 {
		l.failed("user:admin")
	}
	for i := range 60_000 {
		l.failed("user:" + strconv.Itoa(i))
	}
	l.failed("user:" + strings.Repeat("x", 100_000))
	if len(l.fail) > maxAttemptKeys+1 {
		t.Fatalf("%d keys kept", len(l.fail))
	}
	for k := range l.fail {
		if len(k) > 200 {
			t.Fatalf("a key of %d bytes is kept", len(k))
		}
	}
	l.failed("user:admin")
	if l.blocked("user:admin") <= 0 {
		t.Fatal("the flood erased the failures of a real account")
	}
}

// Wrong app passwords never lock the right one out: anyone could cut an account's players off.
func TestXtreamWrongPasswordsDoNotLockAccount(t *testing.T) {
	_, st, srv, _ := syncedServer(t)
	admin, _ := st.Authenticate(context.Background(), "admin", "motdepasse1")
	pw := appPassword(t, st, admin.ID)
	c := newClient(t, srv)
	for range 8 {
		c.do("GET", "/player_api.php?username=admin&password=faux", "")
	}
	if _, body := c.do("GET", "/player_api.php?username=admin&password="+pw, ""); !strings.Contains(body, `"auth":1`) {
		t.Fatalf("right app password refused: %s", body)
	}
}

// What an account may not see stays hidden when the computation is interrupted or fails.
func TestDeniedCategoriesFailClosed(t *testing.T) {
	s, st, srv, admin := syncedServer(t)
	_, u := denied(t, st, srv, admin, "FR | SÉRIES", "FR | SÉRIES 4K")
	serie, err := st.Get(context.Background(), titleID(t, st, "Série Test"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), userKey, u))
	cancel()
	r := httptest.NewRequest("GET", "/", nil).WithContext(ctx)
	forget := func() { s.hidden.mu.Lock(); s.hidden.m = nil; s.hidden.mu.Unlock() }
	forget()
	if s.viewer(r).allows(serie) {
		t.Fatal("request abandoned: the denied series is visible")
	}
	forget()
	st.Close()
	if s.viewer(r).allows(serie) {
		t.Fatal("database error: the denied series is visible")
	}
}

// Only one version of the series is allowed: it is the one played, never the denied main publication, and an episode it
// does not have is refused.
func TestDeniedSeriesVersionNotPlayed(t *testing.T) {
	_, st, srv, admin := syncedServer(t)
	c, _ := denied(t, st, srv, admin, "FR | SÉRIES")
	id := titleID(t, st, "Série Test")
	c.do("GET", fmt.Sprintf("/api/titles/%d/episodes", id), "")
	code, body := c.do("GET", fmt.Sprintf("/api/titles/%d/episodes/9001/stream?direct=1", id), "")
	if code != http.StatusOK || body != "EPISODE1-4K" {
		t.Fatalf("episode 1: %d %q, want the allowed version", code, body)
	}
	if code, body = c.do("GET", fmt.Sprintf("/api/titles/%d/episodes/9002/stream?direct=1", id), ""); code < 400 {
		t.Fatalf("episode 2, only in the denied version: %d %q", code, body)
	}
}

// Markers are shared by everyone: an account only reports on what it may watch, and on real episodes.
func TestCreditsEventsChecked(t *testing.T) {
	_, st, srv, admin := syncedServer(t)
	id := titleID(t, st, "Série Test")
	admin.do("GET", fmt.Sprintf("/api/titles/%d/episodes", id), "")
	post := func(c *client, uid int64, uuid string) int {
		ps, _ := st.Profiles(context.Background(), uid)
		code, _ := c.do("POST", fmt.Sprintf("/api/profiles/%d/credits-events", ps[0].ID),
			fmt.Sprintf(`{"title":%d,"uuid":%q,"season":1,"kind":"leave","at":1400,"target":-1,"duration":1500}`, id, uuid))
		return code
	}
	a, _ := st.Authenticate(context.Background(), "admin", "motdepasse1")
	if code := post(admin, a.ID, "9001"); code != http.StatusNoContent {
		t.Fatalf("real episode: %d", code)
	}
	if code := post(admin, a.ID, "123456"); code != http.StatusNotFound {
		t.Fatalf("made-up episode: %d", code)
	}
	c, u := denied(t, st, srv, admin, "FR | SÉRIES", "FR | SÉRIES 4K")
	if code := post(c, u.ID, "9001"); code != http.StatusNotFound {
		t.Fatalf("denied series: %d", code)
	}
}

// A « skip intro » longer than any opening says nothing.
func TestSkipIntroBounds(t *testing.T) {
	v := readViewing([]store.CreditsEvent{{Kind: store.EventSkipIntro, At: 0, Target: 3000, Duration: 3600}})
	if v.introStart >= 0 {
		t.Fatalf("intro read from %v to %v", v.introStart, v.introEnd)
	}
}

// Expired responses do not stay in memory, whatever is asked for.
func TestExpiredResponsesDropped(t *testing.T) {
	s, _, _, _ := syncedServer(t)
	old := time.Now().Add(-2 * cacheTTL)
	s.mu.Lock()
	s.memos = map[string]memoEntry{"old": {at: old}}
	s.featuredIDs = map[string]featuredSet{"old": {at: old}}
	s.mu.Unlock()
	if _, err := s.memo("new", func() (any, error) { return 1, nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.featured(context.Background(), "movie", "Genre inventé"); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.memos["old"]; ok {
		t.Error("expired memo kept")
	}
	if _, ok := s.featuredIDs["old"]; ok {
		t.Error("expired banner set kept")
	}
}

// Changing a password closes everything that was open with the old one, app passwords included.
func TestPasswordChangeRevokesAppPasswords(t *testing.T) {
	_, st, _, admin := syncedServer(t)
	ctx := context.Background()
	a, _ := st.Authenticate(ctx, "admin", "motdepasse1")
	pw := appPassword(t, st, a.ID)
	if code, body := admin.do("PUT", "/api/me/password", `{"current":"motdepasse1","new":"`+strings.Repeat("é", 40)+`"}`); code != http.StatusBadRequest {
		t.Fatalf("80-byte password: %d %s", code, body)
	}
	if u, _ := st.AppPasswordUser(ctx, "admin", pw); u == nil {
		t.Fatal("a refused change must not revoke anything")
	}
	code, body := admin.do("PUT", "/api/me/password", `{"current":"motdepasse1","new":"motdepasse2"}`)
	expect(t, "change", code, http.StatusNoContent, body)
	if u, _ := st.AppPasswordUser(ctx, "admin", pw); u != nil {
		t.Fatal("app password still accepted")
	}
}
