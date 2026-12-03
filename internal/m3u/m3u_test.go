package m3u

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kinoria/internal/source"
)

var sample = string(rune(0xFEFF)) + "#EXTM3U\n" +
	`#EXTINF:-1 tvg-id="tf1.fr" tvg-name="TF1 HD" tvg-logo="http://logo/tf1.png" group-title="FRANCE, HD",TF1 HD` + "\n" +
	"http://srv.example:8080/live/u/p/12345.ts\n" +
	`#EXTINF:-1 tvg-id="" tvg-logo="" group-title="FILMS 4K",Heat (1995)` + "\n" +
	"http://srv.example:8080/movie/u/p/777.mkv\n" +
	`#EXTINF:-1 group-title="SÉRIES",Lost S01 E01` + "\n" +
	"http://srv.example:8080/series/u/p/888.mkv\n" +
	"#EXTINF:-1,Radio libre\n" +
	"https://radio.example/stream\n"

func TestParse(t *testing.T) {
	es, err := Parse(strings.NewReader(sample))
	if err != nil || len(es) != 4 {
		t.Fatalf("entries: %d, %v", len(es), err)
	}
	tf1 := es[0]
	if tf1.Name != "TF1 HD" || tf1.EPGID != "tf1.fr" || tf1.Group != "FRANCE, HD" || tf1.Key != 12345 || tf1.Logo == "" {
		t.Errorf("TF1: %+v", tf1)
	}
	if !es[1].IsMovie || es[1].Key != 777|vodKeyBit || es[1].Name != "Heat (1995)" { // movies in their own key range
		t.Errorf("movie: %+v", es[1])
	}
	if !es[2].IsSeries {
		t.Errorf("series: %+v", es[2])
	}
	if es[3].Key <= 0 || es[3].Key >= 1<<39 || es[3].Name != "Radio libre" {
		t.Errorf("address without a number: %+v", es[3])
	}
}

func TestClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/liste.m3u" {
			_, _ = io.WriteString(w, strings.ReplaceAll(sample, "http://srv.example:8080", "http://"+r.Host))
			return
		}
		_, _ = io.WriteString(w, "flux "+r.URL.Path)
	}))
	defer srv.Close()
	c := New(srv.URL+"/liste.m3u", "")
	chs, err := c.Channels(context.Background())
	if err != nil || len(chs) != 2 {
		t.Fatalf("channels: %+v, %v", chs, err)
	}
	var movies []source.Item
	if err := c.Each(context.Background(), "movie", func(items []source.Item, _ int) error { movies = items; return nil }); err != nil || len(movies) != 1 || movies[0].Container != "mkv" {
		t.Fatalf("movies: %+v, %v", movies, err)
	}
	resp, err := c.Stream(source.Ref{ID: "12345"}).Open(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "flux /live/u/p/12345.ts" {
		t.Fatalf("stream: %q", b)
	}
}
