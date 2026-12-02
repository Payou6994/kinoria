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

// Juste après un changement de média, le fournisseur refuse un instant (connexion précédente encore comptée) :
// le flux est redemandé et finit par s'ouvrir ; un refus qui dure reste un refus.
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
		t.Fatalf("flux refusé malgré les nouvelles tentatives : %v", err)
	}
	resp.Body.Close()
	if calls.Load() != 3 {
		t.Fatalf("%d demandes, 3 attendues", calls.Load())
	}

	calls.Store(0)
	atomic.StoreInt32(&refuse, 10)
	if _, err := c.Open(context.Background(), "movie", 1, "mkv", ""); !errors.Is(err, ErrBusy) {
		t.Fatalf("refus durable : %v", err)
	}
}
