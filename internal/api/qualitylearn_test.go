package api

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"kinoria/internal/app"
	"kinoria/internal/play"
	"kinoria/internal/source"
	"kinoria/internal/store"
)

// probeFixture: a synced fake provider (movie "Film Test": streams 101 and 102; series "Série Test": publications 500
// with episodes 9001 and 9002, and 501 with episode 9101) and a prober that records the refs it was asked for.
type probeFixture struct {
	s     *Server
	st    *store.Store
	mu    sync.Mutex
	asked []string
	fail  bool
}

func newProbeFixture(t *testing.T) *probeFixture {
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
	_, s := build(st, a, fstest.MapFS{"index.html": {Data: []byte("x")}})
	f := &probeFixture{s: s, st: st}
	s.probeQuality = func(_ context.Context, _ source.Source, r source.Ref) (play.FileInfo, int64, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.asked = append(f.asked, r.Kind+":"+r.ID)
		if f.fail {
			return play.FileInfo{}, 0, errors.New("unreachable")
		}
		return play.FileInfo{VideoCodec: "hevc", Width: 3840, Height: 2160, Duration: 5400}, 4_000_000_000, nil
	}
	return f
}

func (f *probeFixture) probed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.asked...)
}

// movieChecks returns whether each version of the movie (by stream key) is checked.
func (f *probeFixture) movieChecks(t *testing.T, title int64) map[int64]bool {
	t.Helper()
	sts, err := f.st.Streams(context.Background(), title)
	if err != nil {
		t.Fatal(err)
	}
	out := map[int64]bool{}
	for _, st := range sts {
		var tc source.Tech
		if st.Tech != "" {
			_ = json.Unmarshal([]byte(st.Tech), &tc)
		}
		out[st.Key] = tc.Checked != 0
	}
	return out
}

// checkEpisodes records episodes as checked.
func (f *probeFixture) checkEpisodes(t *testing.T, uuids ...string) {
	t.Helper()
	tc, _ := json.Marshal(source.Tech{Checked: 1})
	for _, u := range uuids {
		if err := f.st.SetEpisodeCheck(context.Background(), u, string(tc), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProbeNextMovie(t *testing.T) {
	f := newProbeFixture(t)
	id := titleID(t, f.st, "Film Test")
	ctx := context.Background()
	f.checkEpisodes(t, "9001", "9101") // only the movie is left
	if !f.s.probeNext(ctx) || !f.movieChecks(t, id)[101] || f.movieChecks(t, id)[102] {
		t.Fatalf("first call: asked %v, checks %v", f.probed(), f.movieChecks(t, id))
	}
	if !f.s.probeNext(ctx) || !f.movieChecks(t, id)[102] {
		t.Fatalf("second call: asked %v, checks %v", f.probed(), f.movieChecks(t, id))
	}
	if f.s.probeNext(ctx) {
		t.Fatalf("third call probed: %v", f.probed())
	}
	if got := f.probed(); len(got) != 2 || got[0] != "movie:101" || got[1] != "movie:102" {
		t.Fatalf("asked %v", got)
	}
	// Both probes' leases are gone and counted as served connections (the provider's counter lags).
	if f.s.streams.active() != 0 || f.s.streams.recentlyClosed(1) != 2 {
		t.Fatalf("lease: active %d, recently closed %d", f.s.streams.active(), f.s.streams.recentlyClosed(1))
	}
}

// The episode a profile is at first, then one episode per season of each publication.
func TestProbeNextSeries(t *testing.T) {
	f := newProbeFixture(t)
	ctx := context.Background()
	// The movie is checked already: only the series is left.
	for _, k := range []int64{101, 102} {
		tc, _ := json.Marshal(source.Tech{Checked: 1})
		_ = f.st.SetStreamTech(ctx, "movie", k, string(tc))
	}
	id := titleID(t, f.st, "Série Test")
	u, err := f.st.CreateUser(ctx, "admin", "secret-password", true)
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.st.CreateProfile(ctx, u.ID, "Moi", "fr", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.SaveProgress(ctx, p.ID, id, "9002", 100, 1500); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if !f.s.probeNext(ctx) {
			t.Fatalf("nothing probed, asked %v", f.probed())
		}
	}
	if f.s.probeNext(ctx) {
		t.Fatalf("probed more: %v", f.probed())
	}
	if got := f.probed(); len(got) != 2 || got[0] != "episode:9002" || got[1] != "episode:9101" {
		t.Fatalf("asked %v", got)
	}
}

// A playback that starts stops the probe: its context is cancelled and nothing is saved.
func TestProbeNextYields(t *testing.T) {
	f := newProbeFixture(t)
	id := titleID(t, f.st, "Film Test")
	entered, cancelled := make(chan struct{}), make(chan struct{})
	f.s.probeQuality = func(ctx context.Context, _ source.Source, _ source.Ref) (play.FileInfo, int64, error) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		// A prober that still answers: the cancelled result must not be saved.
		return play.FileInfo{VideoCodec: "hevc", Width: 3840, Height: 2160, Duration: 5400}, 4_000_000_000, nil
	}
	res := make(chan bool, 1)
	go func() { res <- f.s.probeNext(context.Background()) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("prober never called")
	}
	f.s.learning.yield()
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("prober context not cancelled")
	}
	if <-res {
		t.Fatal("a cancelled probe counted as probed")
	}
	for k, c := range f.movieChecks(t, id) {
		if c {
			t.Fatalf("version %d saved after the yield", k)
		}
	}
}

func TestProbeNextRespectsSettings(t *testing.T) {
	f := newProbeFixture(t)
	if err := f.st.SaveSettings(context.Background(), map[string]string{kCreditsEnabled: "0"}); err != nil {
		t.Fatal(err)
	}
	if f.s.probeNext(context.Background()) || len(f.probed()) != 0 {
		t.Fatalf("probed while disabled: %v", f.probed())
	}
}

func TestProbeNextRetryAfterFailure(t *testing.T) {
	f := newProbeFixture(t)
	f.fail = true
	ctx := context.Background()
	for f.s.probeNext(ctx) { // every version, then the series' episodes, each tried once
	}
	n := len(f.probed())
	if n == 0 {
		t.Fatal("nothing tried")
	}
	f.fail = false
	if f.s.probeNext(ctx) || len(f.probed()) != n {
		t.Fatalf("retried before probeRetry: %v", f.probed())
	}
	f.s.learning.mu.Lock()
	for k := range f.s.learning.probeTried {
		f.s.learning.probeTried[k] = time.Now().Add(-probeRetry - time.Minute)
	}
	f.s.learning.mu.Unlock()
	if !f.s.probeNext(ctx) || len(f.probed()) != n+1 {
		t.Fatalf("not retried after probeRetry: %v", f.probed())
	}
}
