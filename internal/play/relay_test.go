package play

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"bingarr/internal/dispatcharr"
	"bingarr/internal/source"
)

func relayGet(t *testing.T, url, rng string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestRelayForwardsRangeWithoutToken(t *testing.T) {
	srv := fakeDispatcharr(t, false, "mkv")
	p := New()
	url, done, err := p.relay.register(dispatcharr.New(srv.URL, "u", "p"), source.Ref{Kind: "movie", ID: movie})
	if err != nil {
		t.Fatal(err)
	}
	resp, body := relayGet(t, url, "")
	if resp.StatusCode != http.StatusOK || body != "0123456789ABCDEFGHIJ" || resp.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("lecture complète = %d %q %v", resp.StatusCode, body, resp.Header)
	}
	resp, body = relayGet(t, url, "bytes=10-")
	if resp.StatusCode != http.StatusPartialContent || body != "ABCDEFGHIJ" || resp.Header.Get("Content-Range") != "bytes 10-19/20" {
		t.Fatalf("lecture partielle = %d %q %v", resp.StatusCode, body, resp.Header)
	}
	done()
	if resp, _ := relayGet(t, url, ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("adresse encore valide après la fin : %d", resp.StatusCode)
	}
}

func TestRangeHelpers(t *testing.T) {
	if rangeStart("bytes=1234-") != 1234 || rangeStart("") != 0 || rangeStart("bytes=-500") != 0 {
		t.Fatal("rangeStart")
	}
	if contentRangeTotal("bytes 0-1/987654") != 987654 || contentRangeTotal("bytes 0-1/*") != 0 {
		t.Fatal("contentRangeTotal")
	}
}

func TestRelayReusesDispatcharrSession(t *testing.T) {
	var opened, joined atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/accounts/token/", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"access":"jeton","refresh":"r"}`)
	})
	mux.HandleFunc("GET /proxy/vod/movie/"+movie, func(w http.ResponseWriter, r *http.Request) {
		opened.Add(1)
		http.Redirect(w, r, "/proxy/vod/movie/"+movie+"/vod_1_abc", http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /proxy/vod/movie/"+movie+"/vod_1_abc", func(w http.ResponseWriter, r *http.Request) {
		joined.Add(1)
		if r.Header.Get("Authorization") != "Bearer jeton" {
			http.Error(w, "auth", http.StatusUnauthorized)
			return
		}
		io.WriteString(w, "data")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	url, done, err := New().relay.register(dispatcharr.New(srv.URL, "u", "p"), source.Ref{Kind: "movie", ID: movie})
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	for range 3 {
		if resp, body := relayGet(t, url, "bytes=0-"); resp.StatusCode != http.StatusOK || body != "data" {
			t.Fatalf("réponse = %d %q", resp.StatusCode, body)
		}
	}
	if opened.Load() != 1 || joined.Load() != 3 {
		t.Fatalf("session non réutilisée : %d ouvertures, %d requêtes de session", opened.Load(), joined.Load())
	}
}
