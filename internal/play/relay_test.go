package play

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"kinoria/internal/source"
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

// openCounter counts the provider opens of a source.
type openCounter struct {
	source.Source
	n atomic.Int32
}

func (c *openCounter) Stream(r source.Ref) source.Stream {
	return countStream{c.Source.Stream(r), &c.n}
}

type countStream struct {
	source.Stream
	n *atomic.Int32
}

func (s countStream) Open(ctx context.Context, rng string) (*http.Response, error) {
	s.n.Add(1)
	return s.Stream.Open(ctx, rng)
}

// hangUpWriter: a client (ffprobe done with the header) that hangs up after n bytes, while its request context is
// still alive (the server has not noticed yet).
type hangUpWriter struct {
	h http.Header
	n int
}

func (w *hangUpWriter) Header() http.Header { return w.h }
func (w *hangUpWriter) WriteHeader(int)     {}
func (w *hangUpWriter) Write(b []byte) (int, error) {
	if len(b) > w.n {
		k := w.n
		w.n = 0
		return k, errors.New("broken pipe")
	}
	w.n -= len(b)
	return len(b), nil
}

// A client that hangs up is not a provider cut: nothing is reopened at the provider and no cut is recorded.
func TestRelayClientHangUpIsNotACut(t *testing.T) {
	fastResume(t)
	src := &openCounter{Source: &fakeDirect{data: "0123456789abcdefghij"}}
	p := New()
	url, done, err := p.relay.register(src, movie)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	before := Relay().Resumes
	req := httptest.NewRequest("GET", url, nil)
	req.Header.Set("Range", "bytes=4-")
	p.relay.ServeHTTP(&hangUpWriter{h: http.Header{}, n: 3}, req)
	if n := src.n.Load(); n != 1 {
		t.Fatalf("provider opened %d times, want 1", n)
	}
	if got := Relay().Resumes; got != before {
		t.Fatalf("%d cut(s) recorded for a client that hung up", got-before)
	}
}

// blockingSource answers with a body that never ends until its request is cancelled, and tells when it is closed.
type blockingSource struct {
	source.Source
	opened, closed chan struct{}
	once           sync.Once
}

func (b *blockingSource) Stream(source.Ref) source.Stream { return b }

func (b *blockingSource) Open(ctx context.Context, _ string) (*http.Response, error) {
	close(b.opened)
	h := http.Header{"Content-Length": {"1000"}, "Content-Range": {"bytes 0-999/1000"}}
	return &http.Response{StatusCode: http.StatusPartialContent, Header: h, Body: &blockingBody{ctx: ctx, b: b}}, nil
}

type blockingBody struct {
	ctx context.Context
	b   *blockingSource
}

func (r *blockingBody) Read([]byte) (int, error) {
	<-r.ctx.Done()
	return 0, r.ctx.Err()
}

func (r *blockingBody) Close() error {
	r.b.once.Do(func() { close(r.b.closed) })
	return nil
}

// The end of a registration closes the provider responses still in flight before returning: the caller gives back
// its lease next, and a playback must not find a second provider connection open.
func TestRelayDoneClosesInFlight(t *testing.T) {
	src := &blockingSource{opened: make(chan struct{}), closed: make(chan struct{})}
	url, done, err := New().relay.register(src, movie)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		req, _ := http.NewRequest("GET", url, nil)
		req.Header.Set("Range", "bytes=0-")
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}()
	select {
	case <-src.opened:
	case <-time.After(5 * time.Second):
		t.Fatal("never opened")
	}
	done()
	select {
	case <-src.closed:
	default:
		t.Fatal("provider response still open after the registration ended")
	}
}
