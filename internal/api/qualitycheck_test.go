package api

import (
	"context"
	"encoding/json"
	"errors"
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

// The provider connection is the lease's: while it is held (a playback, learning, another check) nothing is probed.
func TestCheckAtLaunchSkipsWhenBusy(t *testing.T) {
	var calls atomic.Int32
	st := movieStore(t)
	s := &Server{st: st, probeQuality: func(context.Context, source.Source, source.Ref) (play.FileInfo, int64, error) {
		calls.Add(1)
		return play.FileInfo{VideoCodec: "h264"}, 0, nil
	}}
	title := &store.Title{ID: 1, SourceID: 5, Name: "M"}
	key := "0:check:5"
	if !s.streams.acquire(key, 1, holder{sid: 1, user: "Kinoria", what: "x"}) {
		t.Fatal("lease")
	}
	s.launchCheck(context.Background(), "", title, nil, movieRef, false)
	if calls.Load() != 0 {
		t.Fatal("probed while busy")
	}
	s.streams.release(key, 0)
	s.launchCheck(context.Background(), "", title, nil, movieRef, false)
	if calls.Load() != 1 {
		t.Fatalf("free connection: %d calls", calls.Load())
	}
	if s.streams.active() != 0 {
		t.Fatal("lease not released")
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
