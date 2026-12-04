package api

import (
	"context"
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

func TestTechIsFetchedOnceThenCached(t *testing.T) {
	var calls atomic.Int32
	prov := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("action") != "get_vod_info" || r.URL.Query().Get("vod_id") != "77" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		io.WriteString(w, `{"info":{"video":{"codec_name":"hevc","width":3840,"height":2160,"color_transfer":"smpte2084"},"audio":{"codec_name":"eac3","channels":6}},"movie_data":{"stream_id":77,"container_extension":"mkv"}}`)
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
	srv := httptest.NewServer(New(st, a, fstest.MapFS{"index.html": {Data: []byte("x")}}))
	defer srv.Close()
	c := newClient(t, srv)
	if code, body := c.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`); code != 201 {
		t.Fatalf("setup: %d %s", code, body)
	}

	for i := range 2 {
		code, body := c.do("GET", "/api/titles/1/tech", "")
		if code != 200 || !strings.Contains(body, `"resolution":"4K"`) || !strings.Contains(body, `"hdr":"HDR10"`) || !strings.Contains(body, `"mode":"remux"`) {
			t.Fatalf("call %d: %d %s", i+1, code, body)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("the details must be requested from the provider only once, %d calls", n)
	}
}

// AAC audio is copied in every browser instead of being encoded again (ticket #157); other audio keeps its rules.
func TestAppleAudioCopiesAAC(t *testing.T) {
	s := &Server{play: play.New()}
	ref := source.Ref{Kind: "movie", ID: "1"}
	r := httptest.NewRequest("GET", "/stream", nil)
	if got := s.appleAudio(r, ref, 0, source.Tech{AudioCodec: "aac", Channels: 6}); got != play.AudioCopyAAC {
		t.Fatalf("AAC 5.1 in Chrome: %v", got)
	}
	if got := s.appleAudio(r, ref, 0, source.Tech{AudioCodec: "ac3", Channels: 6}); got != play.AudioAAC51 {
		t.Fatalf("AC3 5.1 in Chrome: %v", got)
	}
	hls := httptest.NewRequest("GET", "/stream?hlsaudio=1", nil)
	if got := s.appleAudio(hls, ref, 0, source.Tech{AudioCodec: "dts", Channels: 6}); got != play.AudioSurround {
		t.Fatalf("DTS on Safari: %v", got)
	}
}
