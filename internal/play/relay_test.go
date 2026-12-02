package play

import (
	"io"
	"net/http"
	"testing"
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

func TestRelayForwardsRange(t *testing.T) {
	src := newFakeProvider(t, false).source()
	p := New()
	url, done, err := p.relay.register(src, movie)
	if err != nil {
		t.Fatal(err)
	}
	resp, body := relayGet(t, url, "")
	if resp.StatusCode != http.StatusOK || body != "0123456789ABCDEFGHIJ" || resp.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("full read = %d %q %v", resp.StatusCode, body, resp.Header)
	}
	resp, body = relayGet(t, url, "bytes=10-")
	if resp.StatusCode != http.StatusPartialContent || body != "ABCDEFGHIJ" || resp.Header.Get("Content-Range") != "bytes 10-19/20" {
		t.Fatalf("partial read = %d %q %v", resp.StatusCode, body, resp.Header)
	}
	done()
	if resp, _ := relayGet(t, url, ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("address still valid after the end: %d", resp.StatusCode)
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

// A seek (new partial request) goes straight to the streaming server obtained at the first open,
// without going through the account address again: the provider only sees one connection.
func TestRelayReusesStreamingServer(t *testing.T) {
	f := newFakeProvider(t, false)
	url, done, err := New().relay.register(f.source(), movie)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	for range 3 {
		if resp, _ := relayGet(t, url, "bytes=10-"); resp.StatusCode != http.StatusPartialContent {
			t.Fatalf("response = %d", resp.StatusCode)
		}
	}
	if f.opened.Load() != 1 || f.served.Load() != 3 {
		t.Fatalf("streaming server not reused: %d opens, %d streaming requests", f.opened.Load(), f.served.Load())
	}
}

// The provider cuts a partial response midway: the relay requests the rest, ffmpeg gets the whole file.
func TestRelayResumesCutResponse(t *testing.T) {
	fastResume(t)
	src := &fakeDirect{data: "0123456789abcdefghij", cuts: 2}
	url, done, err := New().relay.register(src, movie)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	resp, body := relayGet(t, url, "bytes=4-")
	if resp.StatusCode != http.StatusPartialContent || body != "456789abcdefghij" {
		t.Fatalf("read cut then resumed = %d %q", resp.StatusCode, body)
	}
}
