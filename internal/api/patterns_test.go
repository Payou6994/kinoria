package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"kinoria/internal/app"
	"kinoria/internal/patterns"
	"kinoria/internal/play"
	"kinoria/internal/source"
	"kinoria/internal/store"
)

// patternServer starts a server with no provider reachable (patterns must not need one) and an administrator.
func patternServer(t *testing.T) (*httptest.Server, *Server, *client) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	a, err := app.New(context.Background(), st, app.Settings{XtreamURL: "http://127.0.0.1:1", XtreamUser: "u", XtreamPassword: "p"})
	if err != nil {
		t.Fatal(err)
	}
	h, s := build(st, a, fstest.MapFS{"index.html": {Data: []byte("x")}})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := newClient(t, srv)
	c.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`)
	return srv, s, c
}

// fetch: GET with an optional Range header; returns the response and its body.
func (c *client) fetch(path, rng string) (*http.Response, []byte) {
	c.t.Helper()
	req, _ := http.NewRequest("GET", c.url+path, nil)
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func TestPatternsList(t *testing.T) {
	_, _, c := patternServer(t)
	code, body := c.do("GET", "/api/patterns", "")
	expect(t, "list", code, http.StatusOK, body)
	var list []struct {
		ID         string `json:"id"`
		Group      string `json:"group"`
		Title      string `json:"title"`
		Resolution string `json:"resolution"`
		HDR        string `json:"hdr"`
		NotOnPhone bool   `json:"notOnPhone"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err, body)
	}
	if len(list) != 9 {
		t.Fatalf("%d patterns, want 9: %s", len(list), body)
	}
	groups := map[string]int{}
	for _, p := range list {
		groups[p.Group]++
		if p.NotOnPhone != (p.Group == "motion") {
			t.Errorf("%s: notOnPhone=%v", p.ID, p.NotOnPhone)
		}
		if p.Title == "" || p.Resolution == "" {
			t.Errorf("%s: incomplete %+v", p.ID, p)
		}
	}
	if groups["sound"] != 3 || groups["picture"] != 2 || groups["motion"] != 4 {
		t.Errorf("groups: %v", groups)
	}
}

func TestPatternPlayInfo(t *testing.T) {
	_, _, c := patternServer(t)
	type info struct {
		Mode       string
		Container  string
		Duration   int
		HDR        string
		Resolution string
		FrameRate  float64
		Title      struct {
			ID   int64
			Name string
		}
		Tracks []any
	}
	get := func(id string) info {
		code, body := c.do("GET", "/api/patterns/"+id+"/play", "")
		expect(t, id, code, http.StatusOK, body)
		var in info
		if err := json.Unmarshal([]byte(body), &in); err != nil {
			t.Fatal(err, body)
		}
		return in
	}
	if in := get("sound-truehd"); in.Container != "mkv" || in.HDR != "" || in.Mode != "remux" || in.Title.Name == "" || in.Title.ID != 0 || in.Tracks == nil {
		t.Errorf("truehd: %+v", in)
	}
	if in := get("picture-dv"); in.HDR != "Dolby Vision" || in.Container != "mp4" || in.Mode != "direct" || in.Resolution != "4K" || in.Duration != 10 {
		t.Errorf("dv: %+v", in)
	}
	// An MP4 with Dolby audio would have no sound in Chrome: none of the bundled MP4 has audio, so ac3=0 keeps direct.
	if in := get("motion-25"); in.Mode != "direct" || in.FrameRate != 25 {
		t.Errorf("motion: %+v", in)
	}
}

func TestPatternStreamDirectRange(t *testing.T) {
	_, _, c := patternServer(t)
	path := "/api/patterns/sound-eac3/stream?direct=1"
	resp, b := c.fetch(path, "bytes=0-1023")
	if resp.StatusCode != http.StatusPartialContent || len(b) != 1024 {
		t.Fatalf("status %d, %d bytes", resp.StatusCode, len(b))
	}
	if cr := resp.Header.Get("Content-Range"); !strings.HasPrefix(cr, "bytes 0-1023/") {
		t.Errorf("Content-Range %q", cr)
	}
	// Whole file (what a HEAD-like or plain request gets).
	resp, full := c.fetch(path, "")
	if resp.StatusCode != http.StatusOK || len(full) < 10000 || resp.Header.Get("Content-Length") != fmt.Sprint(len(full)) {
		t.Fatalf("full: status %d, %d bytes, length %q", resp.StatusCode, len(full), resp.Header.Get("Content-Length"))
	}
	// Suffix range: the last 100 bytes.
	resp, b = c.fetch(path, "bytes=-100")
	if resp.StatusCode != http.StatusPartialContent || len(b) != 100 || string(b) != string(full[len(full)-100:]) {
		t.Fatalf("suffix: status %d, %d bytes", resp.StatusCode, len(b))
	}
	// Open-ended range.
	resp, b = c.fetch(path, fmt.Sprintf("bytes=%d-", len(full)-10))
	if resp.StatusCode != http.StatusPartialContent || len(b) != 10 {
		t.Fatalf("open range: status %d, %d bytes", resp.StatusCode, len(b))
	}
}

func TestPatternStreamRangePastEnd(t *testing.T) {
	_, _, c := patternServer(t)
	path := "/api/patterns/sound-ac3/stream?direct=1"
	_, full := c.fetch(path, "")
	resp, b := c.fetch(path, fmt.Sprintf("bytes=%d-", len(full)+10))
	if resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("status %d, want 416", resp.StatusCode)
	}
	if want := fmt.Sprintf("bytes */%d", len(full)); resp.Header.Get("Content-Range") != want {
		t.Errorf("Content-Range %q, want %q", resp.Header.Get("Content-Range"), want)
	}
	if strings.Contains(string(b), "fournisseur") {
		t.Errorf("provider wording in the body: %q", b)
	}
}

// A movie holds the only connection: the pattern plays anyway, and the movie keeps its lease.
func TestPatternIgnoresConnectionLimit(t *testing.T) {
	_, s, c := patternServer(t)
	if !s.streams.acquire("1:1:movie:7", 1, holder{sid: 1, uid: 1, user: "autre", what: "le film « X »"}) {
		t.Fatal("lease")
	}
	resp, b := c.fetch("/api/patterns/picture-hdr10/stream?direct=1", "bytes=0-99")
	if resp.StatusCode != http.StatusPartialContent || len(b) != 100 {
		t.Fatalf("pattern refused while a movie plays: %d %s", resp.StatusCode, b)
	}
	if s.streams.active() != 1 || !s.streams.holds("1:1:movie:7") {
		t.Errorf("the movie lease changed: %d active", s.streams.active())
	}
	if n := len(s.activity.list()); n != 0 {
		t.Errorf("%d viewing activities for a pattern", n)
	}
}

func TestPatternKidProfile(t *testing.T) {
	_, _, c := patternServer(t)
	_, body := c.do("POST", "/api/profiles", `{"name":"Léo","lang":"fr","maxAge":6}`)
	var kid struct{ ID int64 }
	_ = json.Unmarshal([]byte(body), &kid)
	if kid.ID == 0 {
		t.Fatal(body)
	}
	code, body := c.do("PUT", "/api/me/profile", fmt.Sprintf(`{"id":%d}`, kid.ID))
	expect(t, "kid profile", code, http.StatusNoContent, body)
	code, body = c.do("GET", "/api/patterns", "")
	expect(t, "list as a kid", code, http.StatusOK, body)
	code, body = c.do("GET", "/api/patterns/motion-50/play", "")
	expect(t, "play as a kid", code, http.StatusOK, body)
	if resp, _ := c.fetch("/api/patterns/motion-50/stream?direct=1", "bytes=0-9"); resp.StatusCode != http.StatusPartialContent {
		t.Errorf("stream as a kid: %d", resp.StatusCode)
	}
}

// The tracks route answers like a movie's: a JSON array (never null).
func TestPatternTracks(t *testing.T) {
	_, _, c := patternServer(t)
	code, body := c.do("GET", "/api/patterns/sound-truehd/tracks", "")
	expect(t, "tracks", code, http.StatusOK, body)
	var tr []any
	if err := json.Unmarshal([]byte(body), &tr); err != nil || tr == nil {
		t.Fatalf("tracks: %v %q", err, body)
	}
}

func TestPatternUnknown(t *testing.T) {
	_, _, c := patternServer(t)
	for _, p := range []string{"/api/patterns/nope/play", "/api/patterns/nope/tracks", "/api/patterns/nope/stream", "/api/patterns/nope/stream?direct=1"} {
		if code, _ := c.do("GET", p, ""); code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", p, code)
		}
	}
}

func TestPatternRequiresSignIn(t *testing.T) {
	srv, _, _ := patternServer(t)
	for _, p := range []string{"/api/patterns", "/api/patterns/sound-ac3/play", "/api/patterns/sound-ac3/stream?direct=1"} {
		r, err := http.Get(srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s without session: %d", p, r.StatusCode)
		}
	}
}

func TestPatternPlayToken(t *testing.T) {
	srv, _, c := patternServer(t)
	path := "/api/patterns/sound-ac3/stream"
	code, body := c.do("GET", "/api/play-token?path="+path, "")
	expect(t, "token", code, http.StatusOK, body)
	var out struct{ Token string }
	if err := json.Unmarshal([]byte(body), &out); err != nil || len(out.Token) < 32 {
		t.Fatalf("token: %s", body)
	}
	r, err := http.Get(srv.URL + path + "?direct=1&t=" + out.Token)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Errorf("stream with token: %d", r.StatusCode)
	}
	r, err = http.Get(srv.URL + "/api/patterns/sound-eac3/stream?direct=1&t=" + out.Token)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusUnauthorized {
		t.Errorf("token of another pattern: %d, want 401", r.StatusCode)
	}
}

// A pattern converted by ffmpeg never reaches the technical details of the catalogue.
func TestFileSeenIgnoresPatterns(t *testing.T) {
	s := &Server{} // no store: any attempt to use it would panic
	s.fileSeen(source.Ref{Kind: "pattern", ID: "sound-ac3", Container: "mkv"}, play.FileInfo{VideoCodec: "h264"}, 1000)
	s.fileChecked(source.Ref{Kind: "pattern", ID: "picture-dv", Container: "mp4"}, play.FileInfo{VideoCodec: "hevc"}, 1000)
}

// MKV patterns are converted on the fly (remux), without any provider.
func TestPatternStreamRemux(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg absent")
	}
	_, _, c := patternServer(t)
	resp, b := c.fetch("/api/patterns/sound-ac3/stream", "")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "video/mp4" || len(b) < 1000 || string(b[4:8]) != "ftyp" {
		t.Fatalf("remux: status %d, type %q, %d bytes", resp.StatusCode, resp.Header.Get("Content-Type"), len(b))
	}
}

// Picture and motion files have no audio track: the remux (audio mapped as optional) must not fail on them.
func TestRemuxVideoOnlyPattern(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg absent")
	}
	p, ok := patterns.Get("motion-25")
	if !ok || p.Audio != "" {
		t.Fatal("motion-25 should have no audio")
	}
	s := &Server{play: play.New()}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/x", nil)
	ref := source.Ref{Kind: "pattern", ID: p.ID, Container: p.Container}
	if err := s.play.ServeRemux(rec, req, patterns.Source{}, ref, 0, 0, play.AudioAAC, play.Subs{}); err != nil {
		t.Fatal(err)
	}
	b := rec.Body.Bytes()
	if len(b) < 1000 || string(b[4:8]) != "ftyp" {
		t.Fatalf("remux of a video-only pattern: %d bytes", len(b))
	}
}

// Pattern conversions (remux, transcode) are capped; direct plays are not.
func TestPatternConversionsCapped(t *testing.T) {
	_, _, c := patternServer(t)
	for i := 0; i < cap(patternSlots); i++ {
		patternSlots <- struct{}{}
	}
	released := false
	release := func() {
		if !released {
			released = true
			for i := 0; i < cap(patternSlots); i++ {
				<-patternSlots
			}
		}
	}
	defer release()
	resp, b := c.fetch("/api/patterns/sound-ac3/stream", "")
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(b), "Trop de mires") {
		t.Fatalf("conversion with the limit held: %d %q, want 503", resp.StatusCode, b)
	}
	resp, b = c.fetch("/api/patterns/sound-ac3/stream?direct=1", "bytes=0-99")
	if resp.StatusCode != http.StatusPartialContent || len(b) != 100 {
		t.Fatalf("direct with the limit held: %d, %d bytes", resp.StatusCode, len(b))
	}
	resp, _ = c.fetch("/api/patterns/picture-dv/stream", "bytes=0-9")
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("direct MP4 with the limit held: %d", resp.StatusCode)
	}
	release()
	if len(patternSlots) != 0 {
		t.Fatalf("%d slots still held", len(patternSlots))
	}
}
