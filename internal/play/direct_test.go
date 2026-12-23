package play

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"kinoria/internal/source"
)

// fakeDirect mimics a clumsy provider: it ignores the end of ranges and may answer with a 200.
type fakeDirect struct {
	source.Source
	data      string
	ignoreAll bool // always answers 200 with the whole file
	cuts      int  // number of responses cut after 3 bytes
	cutWhole  int  // number of whole-file responses cut after 3 bytes
}

type fakeDirectStream struct{ f *fakeDirect }

func (f *fakeDirect) Stream(source.Ref) source.Stream { return fakeDirectStream{f} }

func (s fakeDirectStream) Open(_ context.Context, rng string) (*http.Response, error) {
	d := s.f.data
	from, _, ok := parseRange(rng)
	h := http.Header{"Accept-Ranges": {fmt.Sprintf("0-%d", len(d))}}
	if s.f.ignoreAll || !ok {
		h.Set("Content-Length", fmt.Sprint(len(d)))
		var body io.Reader = strings.NewReader(d)
		if s.f.cutWhole > 0 {
			s.f.cutWhole--
			body = io.LimitReader(body, 3)
		}
		return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(body)}, nil
	}
	if from < 0 { // like the provider: invalid header and bytes from the start
		h.Set("Content-Range", fmt.Sprintf("bytes %d/%d", from, len(d)))
		h.Set("Content-Length", fmt.Sprint(-from+1))
		return &http.Response{StatusCode: 206, Header: h, Body: io.NopCloser(strings.NewReader(d[:-from+1]))}, nil
	}
	h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(d)-1, len(d)))
	h.Set("Content-Length", fmt.Sprint(int64(len(d))-from))
	var body io.Reader = strings.NewReader(d[from:])
	if s.f.cuts > 0 {
		s.f.cuts--
		body = io.LimitReader(body, 3)
	}
	return &http.Response{StatusCode: 206, Header: h, Body: io.NopCloser(body)}, nil
}

// fastResume: resumes without waiting during tests.
func fastResume(t *testing.T) {
	saved := resumeBackoff
	resumeBackoff = []time.Duration{time.Millisecond}
	t.Cleanup(func() { resumeBackoff = saved })
}

func TestServeDirectRanges(t *testing.T) {
	fastResume(t)
	const data = "0123456789abcdefghij"
	cases := []struct {
		rng, body, cr string
		status        int
		ignore        bool
		cuts          int
	}{
		{"bytes=2-12", "23456789abc", "bytes 2-12/20", 206, false, 2},
		{"bytes=2-5", "2345", "bytes 2-5/20", 206, false, 0},
		{"bytes=2-5", "2345", "bytes 2-5/20", 206, true, 0},
		{"bytes=18-", "ij", "bytes 18-19/20", 206, false, 0},
		{"bytes=-3", "hij", "bytes 17-19/20", 206, false, 0},
		{"bytes=15-99", "fghij", "bytes 15-19/20", 206, false, 0},
		{"", data, "", 200, false, 0},
		{"bytes=30-", "", "bytes */20", 416, true, 0},
	}
	for _, c := range cases {
		src := &fakeDirect{data: data, ignoreAll: c.ignore, cuts: c.cuts}
		r := httptest.NewRequest("GET", "/", nil)
		if c.rng != "" {
			r.Header.Set("Range", c.rng)
		}
		w := httptest.NewRecorder()
		if err := ServeDirect(w, r, src, source.Ref{}); err != nil {
			t.Fatalf("%s: %v", c.rng, err)
		}
		if w.Code != c.status || w.Body.String() != c.body || w.Header().Get("Content-Range") != c.cr ||
			w.Header().Get("Accept-Ranges") != "bytes" {
			t.Errorf("%q (ignore=%v): %d %q %q", c.rng, c.ignore, w.Code, w.Body.String(), w.Header().Get("Content-Range"))
		}
		if c.status != 416 && w.Header().Get("Content-Length") != fmt.Sprint(len(c.body)) {
			t.Errorf("%q: Content-Length %s", c.rng, w.Header().Get("Content-Length"))
		}
	}
}

// unsizedDirect answers without any size; its first response breaks after 3 bytes (read error).
type unsizedDirect struct {
	source.Source
	data  string
	broke bool
}

type unsizedStream struct{ f *unsizedDirect }

func (f *unsizedDirect) Stream(source.Ref) source.Stream { return unsizedStream{f} }

type brokenReader struct{ r io.Reader }

func (b brokenReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err == io.EOF {
		return n, io.ErrUnexpectedEOF
	}
	return n, err
}

func (s unsizedStream) Open(_ context.Context, rng string) (*http.Response, error) {
	from, _, ok := parseRange(rng)
	if !ok {
		var body io.Reader = strings.NewReader(s.f.data)
		if !s.f.broke {
			s.f.broke = true
			body = brokenReader{io.LimitReader(body, 3)}
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(body)}, nil
	}
	h := http.Header{"Content-Range": {fmt.Sprintf("bytes %d-%d/*", from, len(s.f.data)-1)}}
	return &http.Response{StatusCode: 206, Header: h, Body: io.NopCloser(strings.NewReader(s.f.data[from:]))}, nil
}

// A response of unknown size broken midway is resumed from the byte reached.
func TestServeDirectUnknownSizeResume(t *testing.T) {
	fastResume(t)
	src := &unsizedDirect{data: "0123456789"}
	rec := httptest.NewRecorder()
	if err := ServeDirect(rec, httptest.NewRequest("GET", "/", nil), src, source.Ref{}); err != nil {
		t.Fatal(err)
	}
	if rec.Body.String() != "0123456789" {
		t.Fatalf("body %q", rec.Body.String())
	}
}

// pastEnd answers every request with a 416 carrying the given Content-Range.
type pastEnd struct {
	source.Source
	cr string
}

func (p pastEnd) Stream(source.Ref) source.Stream { return p }

func (p pastEnd) Open(context.Context, string) (*http.Response, error) {
	h := http.Header{}
	if p.cr != "" {
		h.Set("Content-Range", p.cr)
	}
	return &http.Response{StatusCode: 416, Header: h, Body: io.NopCloser(strings.NewReader(""))}, nil
}

// On a source 416 only a well-formed "bytes */SIZE" reaches the player.
func TestServeDirect416ContentRange(t *testing.T) {
	for cr, want := range map[string]string{
		"bytes */20":         "bytes */20",
		"bytes 0-5/20":       "",
		"garbage\r\nX: y":    "",
		"bytes */20 trailer": "",
		"":                   "",
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Range", "bytes=30-")
		w := httptest.NewRecorder()
		if err := ServeDirect(w, r, pastEnd{cr: cr}, source.Ref{}); err != nil {
			t.Fatal(err)
		}
		if w.Code != 416 || w.Header().Get("Content-Range") != want {
			t.Errorf("source %q: %d, Content-Range %q, want %q", cr, w.Code, w.Header().Get("Content-Range"), want)
		}
	}
}
