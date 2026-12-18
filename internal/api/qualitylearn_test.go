package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"slices"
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

func newProbeFixture(t *testing.T, mods ...func(*app.Settings)) *probeFixture {
	t.Helper()
	ctx := context.Background()
	prov := fakeXtream(t)
	t.Cleanup(prov.Close)
	st := checkStore(t)
	set := app.Settings{XtreamURL: prov.URL, XtreamUser: "u", XtreamPassword: "p", SyncInterval: time.Hour}
	for _, m := range mods {
		m(&set)
	}
	a, err := app.New(ctx, st, set)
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
	// The probes' leases are gone and count as one served connection (one lease key per source) (the provider's counter lags).
	if f.s.streams.active() != 0 || f.s.streams.recentlyClosed(1) != 1 {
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

// A playback that starts stops the probe: its context is cancelled, nothing is saved, the version is not marked as
// tried, and the connection it opened counts as served (the provider's counter lags: the playback must not be refused).
func TestProbeNextYields(t *testing.T) {
	for _, answers := range []bool{false, true} { // ffprobe killed by the context returns an error; a fake may still answer
		f := newProbeFixture(t)
		id := titleID(t, f.st, "Film Test")
		entered, cancelled := make(chan struct{}), make(chan struct{})
		f.s.probeQuality = func(ctx context.Context, _ source.Source, _ source.Ref) (play.FileInfo, int64, error) {
			close(entered)
			<-ctx.Done()
			close(cancelled)
			if answers {
				return play.FileInfo{VideoCodec: "hevc", Width: 3840, Height: 2160, Duration: 5400}, 4_000_000_000, nil
			}
			return play.FileInfo{}, 0, ctx.Err()
		}
		res := make(chan probeResult, 1)
		go func() { res <- f.s.probeStep(context.Background()) }()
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
		if r := <-res; r != probeStopped {
			t.Fatalf("answers=%v: result %v, want probeStopped", answers, r)
		}
		for k, c := range f.movieChecks(t, id) {
			if c {
				t.Fatalf("answers=%v: version %d saved after the yield", answers, k)
			}
		}
		if f.s.streams.active() != 0 || f.s.streams.recentlyClosed(1) != 1 {
			t.Fatalf("answers=%v: lease: active %d, recently closed %d, want 0 and 1", answers, f.s.streams.active(), f.s.streams.recentlyClosed(1))
		}
		f.s.learning.mu.Lock()
		tried := len(f.s.learning.probeTried)
		f.s.learning.mu.Unlock()
		if tried != 0 {
			t.Fatalf("answers=%v: the interrupted version was marked as tried", answers)
		}
	}
}

// A probe is not a learning: the administration's "learning in progress" stays empty, the activity line says what it does.
func TestProbeDoesNotShowAsLearning(t *testing.T) {
	f := newProbeFixture(t)
	var current, what string
	f.s.probeQuality = func(context.Context, source.Source, source.Ref) (play.FileInfo, int64, error) {
		f.s.learning.mu.Lock()
		current, what = f.s.learning.current, f.s.learning.what
		f.s.learning.mu.Unlock()
		return play.FileInfo{}, 0, errors.New("x")
	}
	f.s.probeNext(context.Background())
	if current != "" || what != "la vérification de la qualité de « Film Test »" && what != "la vérification de la qualité de « Série Test »" {
		t.Fatalf("current %q, what %q", current, what)
	}
}

// With both pending, a round that probed gives the learning its turn; one that was interrupted or found the
// connection busy waits, and does not learn in the same round.
func TestBackgroundRoundAlternates(t *testing.T) {
	f := newProbeFixture(t)
	ctx := context.Background()
	learns := 0
	f.s.learnFn = func(context.Context) bool { learns++; return true }
	probedLast := false
	for i, want := range []struct{ probes, learns int }{{1, 0}, {1, 1}, {2, 1}, {2, 2}} {
		if !f.s.backgroundRound(ctx, &probedLast) {
			t.Fatalf("round %d: nothing done", i)
		}
		if got := len(f.probed()); got != want.probes || learns != want.learns {
			t.Fatalf("round %d: %d probes and %d learnings, want %d and %d", i, got, learns, want.probes, want.learns)
		}
	}
}

func TestBackgroundRoundWaitsAfterInterruption(t *testing.T) {
	f := newProbeFixture(t)
	learns := 0
	f.s.learnFn = func(context.Context) bool { learns++; return true }
	// The connection is taken by a playback: the probe is busy.
	f.s.streams.acquire("7:1:movie:9", 0, holder{sid: 1, user: "bob", what: "y"})
	f.s.streams.acquire("8:1:movie:8", 0, holder{sid: 1, user: "eve", what: "z"})
	probedLast := false
	if f.s.backgroundRound(context.Background(), &probedLast) || learns != 0 || len(f.probed()) != 0 {
		t.Fatalf("busy round: learnings %d, probes %v", learns, f.probed())
	}
	// Nothing left to probe: the learning runs.
	f.s.streams.release("7:1:movie:9", 7)
	f.s.streams.release("8:1:movie:8", 8)
	f.checkEpisodes(t, "9001", "9101")
	tc, _ := json.Marshal(source.Tech{Checked: 1})
	for _, k := range []int64{101, 102} {
		_ = f.st.SetStreamTech(context.Background(), "movie", k, string(tc))
	}
	delete(f.s.streams.recent, "7:1:movie:9")
	delete(f.s.streams.recent, "8:1:movie:8")
	if !f.s.backgroundRound(context.Background(), &probedLast) || learns != 1 {
		t.Fatalf("idle probe round: learnings %d", learns)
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

// Nothing to learn (the usual steady state): the learning's turn finds nothing and the round goes on to probe, so
// consecutive rounds all probe instead of waiting learnIdle between versions.
func TestBackgroundRoundProbesWhenNothingToLearn(t *testing.T) {
	f := newProbeFixture(t)
	learns := 0
	f.s.learnFn = func(context.Context) bool { learns++; return false }
	probedLast := false
	for i := 1; i <= 2; i++ {
		if !f.s.backgroundRound(context.Background(), &probedLast) || len(f.probed()) != i {
			t.Fatalf("round %d: probes %v", i, f.probed())
		}
	}
	if learns != 1 {
		t.Fatalf("learning asked %d times, want 1 (its turn after the first probe)", learns)
	}
}

func oneConnection(s *app.Settings) { s.MaxStreams = 1 }

// A background probe that takes the connection between a playback's yield and its acquire (the account check in
// between is a provider round-trip) gives way at once: it never opens the provider, and the playback gets the lease.
func TestPlaybackWinsInterleavedBackgroundLease(t *testing.T) {
	f := newProbeFixture(t, oneConnection)
	entered := make(chan struct{})
	f.s.probeQuality = func(ctx context.Context, _ source.Source, _ source.Ref) (play.FileInfo, int64, error) {
		close(entered)
		<-ctx.Done()
		return play.FileInfo{}, 0, ctx.Err()
	}
	res := make(chan probeResult, 1)
	f.s.afterYield = func() {
		go func() { res <- f.s.probeStep(context.Background()) }()
		select { // the background step either opened the provider or gave up
		case <-entered:
		case r := <-res:
			res <- r
		case <-time.After(5 * time.Second):
			t.Error("background step stuck")
		}
	}
	release, msg, _ := f.s.tryLease(httptest.NewRequest("GET", "/", nil), "movie:1", "le film « Film Test »", 1)
	if release == nil {
		t.Fatalf("playback refused: %s", msg)
	}
	defer release()
	select {
	case <-entered:
		t.Fatal("the background probe opened the provider while a playback was starting")
	default:
	}
	if r := <-res; r != probeStopped {
		t.Fatalf("background step: %v, want probeStopped", r)
	}
}

// A background lease seen by a playback's acquire (it backs off a moment later) is waited for, not a refusal.
func TestTryLeaseWaitsForBackgroundBackOff(t *testing.T) {
	f := newProbeFixture(t, oneConnection)
	for _, key := range []string{"0:probe:1", "0:learn:3"} {
		f.s.streams.acquire(key, 1, holder{sid: 1, user: "Kinoria", what: "x"})
		go func() {
			time.Sleep(300 * time.Millisecond)
			f.s.streams.release(key, 0)
		}()
		release, msg, _ := f.s.tryLease(httptest.NewRequest("GET", "/", nil), "movie:1", "le film « Film Test »", 1)
		if release == nil {
			t.Fatalf("%s: playback refused: %s", key, msg)
		}
		release()
		delete(f.s.streams.recent, "0:1:movie:1")
	}
}

// A parallel request of the same player while the launch probe holds the connection waits for it, then plays.
func TestTryLeaseWaitsForLaunchCheck(t *testing.T) {
	f := newProbeFixture(t, oneConnection)
	f.s.streams.acquire("0:check:1", 1, holder{sid: 1, user: "Kinoria", what: "x"})
	go func() {
		time.Sleep(time.Second)
		f.s.streams.releaseServed("0:check:1")
	}()
	start := time.Now()
	release, msg, _ := f.s.tryLease(httptest.NewRequest("GET", "/", nil), "movie:1", "le film « Film Test »", 1)
	if release == nil {
		t.Fatalf("playback refused after %v: %s", time.Since(start), msg)
	}
	release()
	// A playback holding the connection is not waited for that long: the refusal comes at once.
	f.s.streams.acquire("7:1:movie:9", 1, holder{sid: 1, uid: 7, user: "bob", what: "y"})
	start = time.Now()
	if release, _, _ := f.s.tryLease(httptest.NewRequest("GET", "/", nil), "movie:2", "le film", 1); release != nil {
		t.Fatal("playback allowed over another one")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("refusal took %v", d)
	}
}

// A background episode probe reaches the series like a played episode: the cached list, the publication's sheet and
// the title's qualities (the fixture's file is a fake 4K without HDR: the announced 4K is dropped).
func TestProbeNextSeriesReachesTitle(t *testing.T) {
	f := newProbeFixture(t)
	ctx := context.Background()
	tc, _ := json.Marshal(source.Tech{Checked: 1})
	for _, k := range []int64{101, 102} {
		_ = f.st.SetStreamTech(ctx, "movie", k, string(tc))
	}
	id := titleID(t, f.st, "Série Test")
	if title, _ := f.st.Get(ctx, id); !slices.Contains(title.Quality, "4k") {
		t.Fatalf("before the probes: %v", title.Quality)
	}
	for f.s.probeNext(ctx) {
	}
	if got := f.probed(); !slices.Contains(got, "episode:9101") {
		t.Fatalf("asked %v", got)
	}
	_, raw, ok, err := f.st.StreamTech(ctx, "series", 501)
	var sheet source.Tech
	if err != nil || !ok || json.Unmarshal([]byte(raw), &sheet) != nil || sheet.Checked == 0 || sheet.MeasuredBitrate == 0 {
		t.Fatalf("publication sheet: %q %v %v", raw, ok, err)
	}
	raw, _, err = f.st.StreamEpisodes(ctx, 501)
	var eps []source.Episode
	if err != nil || json.Unmarshal([]byte(raw), &eps) != nil || len(eps) != 1 || eps[0].Tech == nil || eps[0].Tech.Checked == 0 {
		t.Fatalf("cached list: %q %v", raw, err)
	}
	if title, _ := f.st.Get(ctx, id); slices.Contains(title.Quality, "4k") || slices.Contains(title.Quality, "hdr") {
		t.Fatalf("qualities not refreshed: %v", title.Quality)
	}
}

// A title found with nothing left to probe is set aside for learnRecheck: the next steps do not load its versions
// (a finished series' episode lists) again.
func TestProbeStepSetsAsideFinishedTitles(t *testing.T) {
	f := newProbeFixture(t)
	ctx := context.Background()
	for f.s.probeNext(ctx) {
	}
	// The movie, all checked, is left out by the candidates query itself; the series needs its lists to know.
	if skip := f.s.probeSkip(); !slices.Equal(skip, []int64{titleID(t, f.st, "Série Test")}) {
		t.Fatalf("set aside: %v", skip)
	}
	f.s.learning.mu.Lock()
	for id := range f.s.learning.probeSettled {
		f.s.learning.probeSettled[id] = time.Now().Add(-learnRecheck - time.Minute)
	}
	f.s.learning.mu.Unlock()
	if len(f.s.probeSkip()) != 0 {
		t.Fatal("still set aside after learnRecheck")
	}
}
