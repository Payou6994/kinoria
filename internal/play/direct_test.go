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

// fakeDirect imite un fournisseur maladroit : il ignore la fin des plages et peut répondre en 200.
type fakeDirect struct {
	source.Source
	data      string
	ignoreAll bool // répond toujours 200 avec le fichier entier
	cuts      int  // nombre de réponses coupées après 3 octets
}

type fakeDirectStream struct{ f *fakeDirect }

func (f *fakeDirect) Stream(source.Ref) source.Stream { return fakeDirectStream{f} }

func (s fakeDirectStream) Open(_ context.Context, rng string) (*http.Response, error) {
	d := s.f.data
	from, _, ok := parseRange(rng)
	h := http.Header{"Accept-Ranges": {fmt.Sprintf("0-%d", len(d))}}
	if s.f.ignoreAll || !ok {
		h.Set("Content-Length", fmt.Sprint(len(d)))
		return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(d))}, nil
	}
	if from < 0 { // comme le fournisseur : en-tête invalide et octets du début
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

// fastResume : reprises sans attente pendant les tests.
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
			t.Errorf("%q (ignore=%v) : %d %q %q", c.rng, c.ignore, w.Code, w.Body.String(), w.Header().Get("Content-Range"))
		}
		if c.status != 416 && w.Header().Get("Content-Length") != fmt.Sprint(len(c.body)) {
			t.Errorf("%q : Content-Length %s", c.rng, w.Header().Get("Content-Length"))
		}
	}
}
