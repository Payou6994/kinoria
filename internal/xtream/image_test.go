package xtream

import (
	"context"
	"errors"
	"kinoria/internal/source"
	"net/http"
	"net/http/httptest"
	"testing"
)

// An image from a site other than the provider cannot target the local network; the provider's can.
func TestImageRefusesLocalElsewhere(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("png"))
	}))
	defer srv.Close()

	other := New(Config{URL: "http://fournisseur.example:8080", Username: "u", Password: "p"})
	if _, err := other.Image(context.Background(), srv.URL+"/logo.png"); !errors.Is(err, source.ErrLocalAddress) {
		t.Fatalf("local address of another site accepted: %v", err)
	}

	same := New(Config{URL: srv.URL, Username: "u", Password: "p"})
	resp, err := same.Image(context.Background(), srv.URL+"/logo.png")
	if err != nil {
		t.Fatalf("provider image refused: %v", err)
	}
	resp.Body.Close()
}
