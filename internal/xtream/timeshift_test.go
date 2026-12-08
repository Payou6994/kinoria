package xtream

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Ticket #228: the archive address gives the start in the provider's timezone (server_info), by the minute.
func TestTimeshiftURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"user_info":{"auth":1,"status":"Active"},"server_info":{"timezone":"Europe/Paris"}}`))
	}))
	defer srv.Close()
	c := New(Config{URL: srv.URL, Username: "u", Password: "p/w"})
	start := time.Date(2026, 12, 8, 11, 5, 0, 0, time.UTC) // 12:05 in Paris
	got := c.TimeshiftURL(context.Background(), 42, start, 55)
	if want := srv.URL + "/timeshift/u/p%2Fw/55/2026-12-08:12-05/42.ts"; got != want {
		t.Fatalf("TimeshiftURL = %s, want %s", got, want)
	}
}
