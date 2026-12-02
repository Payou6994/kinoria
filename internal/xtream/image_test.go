package xtream

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Une image d'un autre site que le fournisseur ne peut pas viser le réseau local ; celle du fournisseur, si.
func TestImageRefusesLocalElsewhere(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("png"))
	}))
	defer srv.Close()

	other := New(Config{URL: "http://fournisseur.example:8080", Username: "u", Password: "p"})
	if _, err := other.Image(context.Background(), srv.URL+"/logo.png"); !errors.Is(err, errLocalAddress) {
		t.Fatalf("adresse locale d'un autre site acceptée : %v", err)
	}

	same := New(Config{URL: srv.URL, Username: "u", Password: "p"})
	resp, err := same.Image(context.Background(), srv.URL+"/logo.png")
	if err != nil {
		t.Fatalf("image du fournisseur refusée : %v", err)
	}
	resp.Body.Close()
}
