package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"kinoria/internal/app"
	"kinoria/internal/play"
	"kinoria/internal/source"
	"kinoria/internal/store"
)

// movieStore holds one movie version (stream key 5) with no sheet.
func movieStore(t *testing.T) *store.Store {
	t.Helper()
	st := checkStore(t)
	if err := st.UpsertGroups(context.Background(), []store.Group{{Title: store.Title{Kind: "movie", SourceID: 5, Ident: "m", Name: "M"},
		Streams: []store.Stream{{Kind: "movie", Key: 5, Name: "M"}}}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	return st
}

var movieRef = source.Ref{Kind: "movie", ID: "5", Container: "mkv"}

func movieChecked(t *testing.T, st *store.Store) bool {
	t.Helper()
	_, raw, ok, err := st.StreamTech(context.Background(), "movie", 5)
	if err != nil || !ok {
		t.Fatalf("stream: %v %v", ok, err)
	}
	var tc source.Tech
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &tc)
	}
	return tc.Checked != 0
}

func TestCheckAtLaunchSaves(t *testing.T) {
	st := movieStore(t)
	s := &Server{st: st, probeQuality: func(context.Context, source.Source, source.Ref) (play.FileInfo, int64, error) {
		return play.FileInfo{VideoCodec: "hevc", Width: 3840, Height: 2160, Duration: 7200}, 4_500_000_000, nil
	}}
	s.checkAtLaunch(context.Background(), nil, movieRef, false)
	if !movieChecked(t, st) {
		t.Fatal("sheet not checked")
	}
}

func TestCheckAtLaunchTimeout(t *testing.T) {
	st := movieStore(t)
	s := &Server{st: st, probeQuality: func(ctx context.Context, _ source.Source, _ source.Ref) (play.FileInfo, int64, error) {
		<-ctx.Done()
		return play.FileInfo{}, 0, ctx.Err()
	}}
	start := time.Now()
	s.checkAtLaunch(context.Background(), nil, movieRef, false)
	if d := time.Since(start); d > 3500*time.Millisecond {
		t.Fatalf("waited %v", d)
	}
	if movieChecked(t, st) {
		t.Fatal("something saved")
	}
}

func TestCheckAtLaunchSkipsChecked(t *testing.T) {
	var calls atomic.Int32
	s := &Server{st: movieStore(t), probeQuality: func(context.Context, source.Source, source.Ref) (play.FileInfo, int64, error) {
		calls.Add(1)
		return play.FileInfo{}, 0, errors.New("unexpected")
	}}
	s.checkAtLaunch(context.Background(), nil, movieRef, true)
	if calls.Load() != 0 {
		t.Fatal("probed a checked version")
	}
}

// The provider connection is the lease's: while it is held (a playback, learning, another check) or was just given
// back by a playback, nothing is probed; once free, the probe runs, releases its lease and counts as a served connection.
func TestCheckAtLaunchSkipsWhenBusy(t *testing.T) {
	var calls atomic.Int32
	s := &Server{st: movieStore(t), probeQuality: func(context.Context, source.Source, source.Ref) (play.FileInfo, int64, error) {
		calls.Add(1)
		return play.FileInfo{VideoCodec: "h264"}, 0, nil
	}}
	title := &store.Title{ID: 1, SourceID: 5, Name: "M"}
	run := func() int32 {
		before := calls.Load()
		s.launchCheck(context.Background(), nil, "movie:1", title, nil, movieRef, false)
		return calls.Load() - before
	}
	// Another check of the same version.
	s.streams.acquire("0:check:1", 1, holder{sid: 1, user: "Kinoria", what: "x"})
	if run() != 0 {
		t.Fatal("probed during another check")
	}
	s.streams.release("0:check:1", 0)
	delete(s.streams.recent, "0:check:1")
	// A playback of the same source (one connection).
	s.streams.acquire("7:1:movie:9", 1, holder{sid: 1, user: "bob", what: "y"})
	if run() != 0 {
		t.Fatal("probed during a playback")
	}
	// The same playback just closed: its connection is still in its grace period.
	s.streams.release("7:1:movie:9", 7)
	if run() != 0 {
		t.Fatal("probed within the grace period of a playback")
	}
	// A playback of another source does not matter.
	delete(s.streams.recent, "7:1:movie:9")
	s.streams.acquire("7:2:movie:9", 1, holder{sid: 2, user: "bob", what: "y"})
	if run() != 1 {
		t.Fatal("not probed with a free connection")
	}
	if s.streams.active() != 1 {
		t.Fatal("check lease not released")
	}
	// The probe used the connection: the provider's lagging counter is discounted for the playback that follows.
	if n := s.streams.recentlyClosed(1); n != 1 {
		t.Fatalf("recentlyClosed = %d, want 1", n)
	}
}

// Only a native player (?direct=1) triggers the probe; the web player never does.
func TestWebPlayDoesNotCheck(t *testing.T) {
	prov := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("action") != "get_vod_info" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, `{"info":{"video":{"codec_name":"hevc","width":3840,"height":2160}},"movie_data":{"stream_id":77,"container_extension":"mkv"}}`)
	}))
	defer prov.Close()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Upsert(ctx, []store.Title{{Kind: "movie", SourceID: 77, UUID: "abc", Name: "Dune", Poster: "p"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	a, err := app.New(ctx, st, app.Settings{XtreamURL: prov.URL, XtreamUser: "u", XtreamPassword: "p"})
	if err != nil {
		t.Fatal(err)
	}
	h, s := build(st, a, fstest.MapFS{"index.html": {Data: []byte("x")}})
	var calls atomic.Int32
	s.probeQuality = func(context.Context, source.Source, source.Ref) (play.FileInfo, int64, error) {
		calls.Add(1)
		return play.FileInfo{VideoCodec: "hevc", Width: 3840, Height: 2160}, 0, nil
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := newClient(t, srv)
	if code, body := c.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`); code != 201 {
		t.Fatalf("setup: %d %s", code, body)
	}
	c.do("GET", "/api/titles/1/play", "")
	if calls.Load() != 0 {
		t.Fatal("web play probed")
	}
	if code, body := c.do("GET", "/api/titles/1/play?direct=1", ""); !strings.Contains(body, "direct") {
		t.Fatalf("direct: %d %s", code, body)
	}
	if calls.Load() != 1 {
		t.Fatalf("native play: %d probes", calls.Load())
	}
}

// nativeServer: a synced fake provider with a counting prober; calls records the probes and whether a playback lease
// (movie:/series: key) was already held when the prober ran.
func nativeServer(t *testing.T) (c *client, titles func(name string) int64, calls *atomic.Int32, early *atomic.Int32) {
	t.Helper()
	ctx := context.Background()
	prov := fakeXtream(t)
	t.Cleanup(prov.Close)
	st := checkStore(t)
	a, err := app.New(ctx, st, app.Settings{XtreamURL: prov.URL, XtreamUser: "u", XtreamPassword: "p", SyncInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if !a.Syncer.Run(ctx) {
		t.Fatalf("sync: %+v", a.Syncer.Status())
	}
	h, s := build(st, a, fstest.MapFS{"index.html": {Data: []byte("x")}})
	calls, early = new(atomic.Int32), new(atomic.Int32)
	s.probeQuality = func(context.Context, source.Source, source.Ref) (play.FileInfo, int64, error) {
		calls.Add(1)
		s.streams.mu.Lock()
		for k := range s.streams.who {
			if strings.Contains(k, ":movie:") || strings.Contains(k, ":series:") {
				early.Add(1)
			}
		}
		s.streams.mu.Unlock()
		return play.FileInfo{}, 0, errors.New("not saved")
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c = newClient(t, srv)
	if code, body := c.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`); code != 201 {
		t.Fatalf("setup: %d %s", code, body)
	}
	return c, func(name string) int64 { return titleID(t, st, name) }, calls, early
}

// A native movie playback probes before taking its playback lease, once: a seek (second request) does not probe again.
func TestNativeMovieStreamChecks(t *testing.T) {
	c, id, calls, early := nativeServer(t)
	path := fmt.Sprintf("/api/titles/%d/stream?direct=1", id("Film Test"))
	if code, body := c.do("GET", path, ""); code != 200 || body != "MOVIE101" {
		t.Fatalf("stream: %d %q", code, body)
	}
	if calls.Load() != 1 || early.Load() != 0 {
		t.Fatalf("probes %d, with the playback lease held %d", calls.Load(), early.Load())
	}
	if code, body := c.do("GET", path, ""); code != 200 || body != "MOVIE101" {
		t.Fatalf("seek: %d %q", code, body)
	}
	if calls.Load() != 1 {
		t.Fatalf("seek probed again: %d", calls.Load())
	}
}

func TestNativeEpisodeStreamChecks(t *testing.T) {
	c, id, calls, early := nativeServer(t)
	path := fmt.Sprintf("/api/titles/%d/episodes/9001/stream?direct=1", id("Série Test"))
	if code, body := c.do("GET", path, ""); code != 200 || body != "EPISODE1" {
		t.Fatalf("stream: %d %q", code, body)
	}
	if calls.Load() != 1 || early.Load() != 0 {
		t.Fatalf("probes %d, with the playback lease held %d", calls.Load(), early.Load())
	}
	if code, _ := c.do("GET", path, ""); code != 200 || calls.Load() != 1 {
		t.Fatalf("seek: %d probes", calls.Load())
	}
}

// Launch probes share one lease key per source, and only a probe that reached the provider is discounted from its
// lagging counter: missing ffprobe opens nothing, and two checked versions leave a single entry.
func TestLaunchCheckLeaseKey(t *testing.T) {
	var keys []string
	var probeErr error
	s := &Server{st: movieStore(t)}
	s.probeQuality = func(context.Context, source.Source, source.Ref) (play.FileInfo, int64, error) {
		s.streams.mu.Lock()
		for k := range s.streams.who {
			keys = append(keys, k)
		}
		s.streams.mu.Unlock()
		return play.FileInfo{VideoCodec: "h264"}, 0, probeErr
	}
	title := &store.Title{ID: 1, SourceID: 5, Name: "M"}
	run := func(ref source.Ref) {
		s.launchCheck(context.Background(), nil, "movie:1", title, nil, ref, false)
		s.streams.mu.Lock()
		for k := range s.streams.recent { // past the grace period
			s.streams.recent[k] = time.Now().Add(-leaseGrace)
		}
		s.streams.mu.Unlock()
	}
	probeErr = play.ErrNoFFmpeg
	run(movieRef)
	if len(keys) != 1 || keys[0] != "0:check:1" {
		t.Fatalf("lease keys %v, want [0:check:1]", keys)
	}
	if n := s.streams.recentlyClosed(1); n != 0 {
		t.Fatalf("missing ffprobe counted as a served connection: %d", n)
	}
	probeErr = nil
	run(source.Ref{Kind: "movie", ID: "6", Container: "mkv"})
	run(source.Ref{Kind: "movie", ID: "7", Container: "mkv"})
	if n := s.streams.recentlyClosed(1); n != 1 {
		t.Fatalf("recentlyClosed = %d, want 1 (one key per source)", n)
	}
}

// A version whose launch probe failed or timed out is not probed again at every resume: it waits for probeRetry.
func TestLaunchCheckRemembersFailure(t *testing.T) {
	var calls atomic.Int32
	s := &Server{st: movieStore(t), probeQuality: func(context.Context, source.Source, source.Ref) (play.FileInfo, int64, error) {
		calls.Add(1)
		return play.FileInfo{}, 0, errors.New("unreadable")
	}}
	title := &store.Title{ID: 1, SourceID: 5, Name: "M"}
	for range 2 {
		s.launchCheck(context.Background(), nil, "movie:1", title, nil, movieRef, false)
		s.streams.mu.Lock()
		for k := range s.streams.recent { // a pause longer than the grace period
			s.streams.recent[k] = time.Now().Add(-leaseGrace)
		}
		s.streams.mu.Unlock()
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("probed %d times, want 1", n)
	}
}

// Two first requests of a native player at once: one probe, not two connections.
func TestLaunchCheckAlone(t *testing.T) {
	var l streamLeases
	h := holder{sid: 1, user: "Kinoria", what: "x"}
	if !l.acquireAlone("0:check:1", 1, h) || l.acquireAlone("0:check:1", 1, h) {
		t.Fatal("a second probe got the same connection")
	}
	l.release("0:check:1", 0)
	if !l.acquireAlone("0:check:1", 1, h) {
		t.Fatal("refused although the first probe is over")
	}
}
