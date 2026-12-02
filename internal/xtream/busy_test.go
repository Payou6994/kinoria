package xtream

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// Right after a media change, the provider refuses for a moment (previous connection still counted):
// the stream is requested again and ends up opening; a lasting refusal stays a refusal.
func TestOpenRetriesWhileBusy(t *testing.T) {
	saved := busyRetries
	busyRetries = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { busyRetries = saved }()

	var calls atomic.Int32
	refuse := int32(2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= atomic.LoadInt32(&refuse) {
			w.WriteHeader(458)
			return
		}
		_, _ = w.Write([]byte("flux"))
	}))
	defer srv.Close()
	c := New(Config{URL: srv.URL, Username: "u", Password: "p"})

	resp, err := c.Open(context.Background(), "movie", 1, "mkv", "")
	if err != nil {
		t.Fatalf("stream refused despite retries: %v", err)
	}
	resp.Body.Close()
	if calls.Load() != 3 {
		t.Fatalf("%d requests, 3 expected", calls.Load())
	}

	calls.Store(0)
	atomic.StoreInt32(&refuse, 10)
	if _, err := c.Open(context.Background(), "movie", 1, "mkv", ""); !errors.Is(err, ErrBusy) {
		t.Fatalf("lasting refusal: %v", err)
	}
}
