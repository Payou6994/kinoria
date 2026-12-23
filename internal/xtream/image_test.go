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

// The provider's own address cannot redirect a stream, an image or a catalogue call to the local network.
func TestProviderRedirectsGuarded(t *testing.T) {
	c := New(Config{URL: "http://203.0.113.7:8080", Username: "u", Password: "p"})
	hit := false
	local := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer local.Close()
	for name, client := range map[string]*http.Client{"catalogue": c.api, "stream": c.stream, "image": c.images} {
		if resp, err := client.Get(local.URL); !errors.Is(err, source.ErrLocalAddress) || hit {
			if resp != nil {
				resp.Body.Close()
			}
			t.Errorf("%s: %v", name, err)
		}
	}
}
