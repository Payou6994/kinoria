package xtream

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kinoria/internal/source"
)

const (
	user = "client"
	pass = "s3cr3t-pass"
)

// fakeServer mimics an Xtream panel from the recorded responses in testdata/.
func fakeServer(t *testing.T, files map[string]string) (*httptest.Server, *Client) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/player_api.php", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("username") != user || q.Get("password") != pass {
			w.Write([]byte(`{"user_info":{"auth":0}}`))
			return
		}
		key := q.Get("action")
		if id := q.Get("category_id"); id != "" {
			key += "?" + id
		}
		name, ok := files[key]
		if !ok {
			http.NotFound(w, r)
			return
		}
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(b)
	})
	mux.HandleFunc("/movie/"+user+"/"+pass+"/", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/1687131.mkv") {
			http.Error(w, "max connections", 458)
			return
		}
		w.Header().Set("Content-Range", "bytes 10-19/20")
		w.WriteHeader(http.StatusPartialContent)
		w.Write([]byte("ABCDEFGHIJ"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := New(Config{URL: srv.URL + "/", Username: user, Password: pass, Delay: time.Millisecond})
	c.gate.sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() } // no real wait in tests
	return srv, c
}

func TestAccount(t *testing.T) {
	_, c := fakeServer(t, map[string]string{"": "account.json"})
	a, err := c.Account(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != "Active" || a.ActiveCons != 1 || a.MaxConnections != 2 || a.Expires.Year() != 2027 || len(a.Formats) != 2 || a.Trial {
		t.Fatalf("account = %+v", a)
	}

	_, bad := fakeServer(t, map[string]string{"": "account_bad.json"})
	if _, err := bad.Account(context.Background()); !errors.Is(err, ErrAuth) {
		t.Fatalf("credentials rejected: %v", err)
	}
}

func TestMoviesTolerateMessyJSON(t *testing.T) {
	_, c := fakeServer(t, map[string]string{"get_vod_streams": "vod_streams.json", "get_vod_categories": "vod_categories.json"})
	cats, err := c.VODCategories(context.Background())
	if err != nil || len(cats) != 2 || cats[0].Name != "|FR| 4K DOLBY VISION" || cats[1].ParentID != "" {
		t.Fatalf("categories = %+v, %v", cats, err)
	}
	ms, err := c.Movies(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 3 {
		t.Fatalf("3 readable movies expected (stream_id \"abc\" ignored): %+v", ms)
	}
	a, b, d := ms[0], ms[1], ms[2]
	if a.StreamID != 1687131 || a.TMDBID != "333371" || a.Container != "mkv" || a.Rating < 6.99 || a.Added.Unix() != 1770215259 || a.CategoryIDs[0] != "13142" {
		t.Errorf("movie 1 = %+v", a)
	}
	if b.StreamID != 1651392 || b.TMDBID != "" || b.Container != "mp4" || b.Year != 2016 || b.Added.Year() != 2024 || b.CategoryIDs[0] != "13143" {
		t.Errorf("movie 2 (text, tmdb 0, plain date) = %+v", b)
	}
	if d.Name != "Sans nom mais avec titre" || d.Added.Unix() != 1700000000 || d.Year != 2019 || d.Rating != 7 {
		t.Errorf("movie 3 (title, milliseconds, release_date) = %+v", d)
	}
}

func TestMovieInfoTech(t *testing.T) {
	_, c := fakeServer(t, map[string]string{"get_vod_info": "vod_info.json"})
	in, err := c.MovieInfo(context.Background(), 1687131)
	if err != nil {
		t.Fatal(err)
	}
	tc := in.Tech
	if tc.VideoCodec != "hevc" || tc.Width != 3840 || tc.HDR != "Dolby Vision" || tc.FrameRate != "23,976" || tc.AudioCodec != "truehd" || tc.Channels != 8 || tc.Bitrate != 15207 || tc.Duration != 6240 {
		t.Errorf("technical details (png cover ignored, audio as object) = %+v", tc)
	}
	if in.Plot != "Une jeune femme…" || in.Cast != "John Goodman" || in.Backdrop == "" || in.Movie.TMDBID != "333371" || in.Movie.Year != 2016 {
		t.Errorf("details = %+v", in)
	}

	_, c2 := fakeServer(t, map[string]string{"get_vod_info": "vod_info_empty.json"})
	empty, err := c2.MovieInfo(context.Background(), 77)
	if err != nil || empty.Movie.StreamID != 77 || empty.Tech.Container != "mp4" || empty.Tech.VideoCodec != "" {
		t.Errorf("empty info (\"info\": []) = %+v, %v", empty, err)
	}
}

func TestSeriesAndEpisodes(t *testing.T) {
	_, c := fakeServer(t, map[string]string{"get_series": "series.json", "get_series_info": "series_info.json"})
	ss, err := c.SeriesList(context.Background(), "")
	if err != nil || len(ss) != 1 {
		t.Fatalf("series = %+v, %v", ss, err)
	}
	if s := ss[0]; s.SeriesID != 5001 || s.Year != 2005 || s.LastModified.Unix() != 1700000000 || s.TMDBID != "12345" || s.Backdrop != "https://i/b.jpg" {
		t.Errorf("series = %+v", s)
	}
	info, err := c.SeriesInfo(context.Background(), 5001)
	if err != nil {
		t.Fatal(err)
	}
	eps := info.Episodes
	if len(eps) != 3 || eps[0].ID != 9011 || eps[1].ID != 9012 || eps[2].ID != 9021 {
		t.Fatalf("season/number order: %+v", eps)
	}
	if eps[0].Container != "mkv" || eps[0].Duration != 1289 || eps[0].Tech.VideoCodec != "h264" || eps[0].Tech.Channels != 2 || eps[0].Tech.Bitrate != 1800 {
		t.Errorf("episode 1 = %+v", eps[0])
	}
	if eps[1].Duration != 21*60+32 || eps[2].Season != 2 || eps[2].Image != "https://i/e21.jpg" {
		t.Errorf("HH:MM:SS duration, season inferred from the key: %+v / %+v", eps[1], eps[2])
	}

	_, c2 := fakeServer(t, map[string]string{"get_series_info": "series_info_nested.json"})
	nested, err := c2.SeriesInfo(context.Background(), 1)
	if err != nil || len(nested.Episodes) != 2 || nested.Episodes[1].Season != 2 {
		t.Errorf("list of lists = %+v, %v", nested, err)
	}
}

func TestOpenStream(t *testing.T) {
	saved := busyRetries
	busyRetries = nil // "connections busy" refusal returned at once (retries: busy_test.go)
	defer func() { busyRetries = saved }()
	_, c := fakeServer(t, nil)
	resp, err := c.Open(context.Background(), "movie", 1687131, "mkv", "bytes=10-")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || string(body) != "ABCDEFGHIJ" {
		t.Fatalf("stream = %d %q", resp.StatusCode, body)
	}
	if _, err := c.Open(context.Background(), "movie", 1, "mkv", ""); !errors.Is(err, source.ErrBusy) {
		t.Fatalf("connections saturated (458): %v", err)
	}
}

func TestErrorsNeverLeakCredentials(t *testing.T) {
	c := New(Config{URL: "http://127.0.0.1:1", Username: user, Password: pass, Delay: time.Millisecond})
	c.gate.sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
	_, err1 := c.Movies(context.Background(), "")
	_, err2 := c.Open(context.Background(), "movie", 1, "mkv", "")
	for _, err := range []error{err1, err2} {
		if err == nil || strings.Contains(err.Error(), pass) || strings.Contains(err.Error(), user) {
			t.Fatalf("error expected, without credentials: %v", err)
		}
	}
}

func TestRetryAfterRefusal(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) < 3 {
			w.Header().Set("Retry-After", "5")
			http.Error(w, "slow down", http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	c := New(Config{URL: srv.URL, Username: user, Password: pass, Delay: time.Millisecond})
	var waited []time.Duration
	c.gate.sleep = func(ctx context.Context, d time.Duration) error {
		if d > time.Millisecond {
			waited = append(waited, d)
		}
		return nil
	}
	ms, err := c.Movies(context.Background(), "")
	if err != nil || len(ms) != 0 || calls.Load() != 3 {
		t.Fatalf("after two refusals: %v, %d calls", err, calls.Load())
	}
	if len(waited) < 2 || waited[0] != 5*time.Second {
		t.Fatalf("waits after refusal (Retry-After): %v", waited)
	}
}

func TestFlexHelpers(t *testing.T) {
	for in, want := range map[string]int{"6240": 6240, "01:44:00": 6240, "104:00": 6240, "": 0, "x": 0} {
		if got := ParseDuration(in); got != want {
			t.Errorf("ParseDuration(%q) = %d", in, got)
		}
	}
	if yearOf("", "10/03/2016") != 2016 || yearOf("Saison 12345") != 0 {
		t.Error("yearOf")
	}
	if ParseTime("2024-05-22").Year() != 2024 || !ParseTime("n'importe quoi").IsZero() {
		t.Error("ParseTime")
	}
}

func TestAdapterEach(t *testing.T) {
	_, c := fakeServer(t, map[string]string{"get_vod_streams": "vod_streams.json", "get_vod_categories": "vod_categories.json"})
	var got []source.Item
	err := c.Each(context.Background(), "movie", func(items []source.Item, total int) error {
		if total != 3 {
			t.Errorf("total = %d", total)
		}
		got = append(got, items...)
		return nil
	})
	if err != nil || len(got) != 3 {
		t.Fatalf("Each = %+v, %v", got, err)
	}
	if got[0].Key != 1687131 || got[0].Category != "|FR| 4K DOLBY VISION" || got[0].Container != "mkv" || got[0].TMDBID != "333371" {
		t.Errorf("publication 1 = %+v", got[0])
	}
	if got[1].Category != "FR | DRAME" || got[1].Year != 2016 {
		t.Errorf("publication 2 = %+v", got[1])
	}
	if c.Kind() != "xtream" {
		t.Error("an Xtream source is not grouped")
	}
}

func TestRedactHidesStreamToken(t *testing.T) {
	c := New(Config{URL: "http://exemple.test", Username: "jean", Password: "secret"})
	got := c.redact(`Get "http://vod.exemple.test:80/movie/jean/secret/12.mkv?token=ABC123": context canceled`)
	if strings.Contains(got, "ABC123") || strings.Contains(got, "secret") || strings.Contains(got, "jean") {
		t.Fatalf("secret visible: %s", got)
	}
	if !strings.Contains(got, `12.mkv?***"`) {
		t.Fatalf("address unrecognisable: %s", got)
	}
}

func TestTechOfDolbyVisionAndAudioProfile(t *testing.T) {
	var info struct {
		Video List[rawStreamInfo] `json:"video"`
		Audio List[rawStreamInfo] `json:"audio"`
	}
	raw := `{"video":{"codec_name":"hevc","width":3840,"height":2160,"color_transfer":"smpte2084","codec_tag_string":"[0][0][0][0]",
		"side_data_list":[{"side_data_type":"DOVI configuration record","dv_profile":8}]},
		"audio":[{"codec_name":"dts","profile":"DTS-HD MA","channels":8,"tags":{"language":"fre","title":"VFF"}},
			{"codec_name":"truehd","profile":"Dolby TrueHD + Dolby Atmos","channels":8,"tags":{"language":"eng"}}]}`
	if err := json.Unmarshal([]byte(raw), &info); err != nil {
		t.Fatal(err)
	}
	tc := techOf("mkv", 60000, 0, info.Video, info.Audio)
	if tc.HDR != "Dolby Vision" || tc.AudioProfile != "DTS-HD MA" || tc.Channels != 8 {
		t.Fatalf("details: %+v", tc)
	}
	if len(tc.Audio) != 2 || tc.Audio[0].Lang != "fre" || tc.Audio[0].Title != "VFF" || tc.Audio[1].Profile != "Dolby TrueHD + Dolby Atmos" {
		t.Fatalf("audio tracks: %+v", tc.Audio)
	}
}

// A request past the end of the file: the provider's 416 reaches the player, which recovers with the size it carries.
func TestOpenPastTheEnd(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		w.Header().Set("Content-Range", "bytes */100")
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
	}))
	defer srv.Close()
	c := New(Config{URL: srv.URL, Username: "u", Password: "p"})
	resp, err := c.Open(context.Background(), "movie", 1, "mkv", "bytes=200-")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestedRangeNotSatisfiable || resp.Header.Get("Content-Range") != "bytes */100" || hits != 1 {
		t.Fatalf("%d %q, %d requests", resp.StatusCode, resp.Header.Get("Content-Range"), hits)
	}
}
