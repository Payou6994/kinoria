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

	"bingarr/internal/app"
	"bingarr/internal/store"
)

func TestTechIsFetchedOnceThenCached(t *testing.T) {
	var calls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/accounts/token/", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"access":"jeton","refresh":"r"}`)
	})
	mux.HandleFunc("GET /api/vod/movies/77/provider-info/", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.WriteString(w, `{"container_extension":"mkv","video":{"codec_name":"hevc","width":3840,"height":2160,"color_transfer":"smpte2084"},"audio":{"codec_name":"eac3","channels":6}}`)
	})
	dispatcharr := httptest.NewServer(mux)
	defer dispatcharr.Close()

	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Upsert(ctx, []store.Title{{Kind: "movie", SourceID: 77, UUID: "abc", Name: "Dune", Poster: "p"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	a, err := app.New(ctx, st, app.Settings{DispatcharrURL: dispatcharr.URL, DispatcharrUser: "u", DispatcharrPassword: "p"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(st, a, fstest.MapFS{"index.html": {Data: []byte("x")}}))
	defer srv.Close()
	c := newClient(t, srv)
	if code, body := c.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`); code != 201 {
		t.Fatalf("setup : %d %s", code, body)
	}

	for i := range 2 {
		code, body := c.do("GET", "/api/titles/1/tech", "")
		if code != 200 || !strings.Contains(body, `"resolution":"4K"`) || !strings.Contains(body, `"hdr":"HDR10"`) || !strings.Contains(body, `"mode":"remux"`) {
			t.Fatalf("appel %d : %d %s", i+1, code, body)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("la fiche doit être demandée une seule fois à Dispatcharr, %d appels", n)
	}
}
