package tmdb

import (
	"net/http"
	"strings"
	"testing"
)

// Une erreur réseau ne doit pas contenir la clé v3, envoyée dans l'adresse (api_key=…).
func TestNetworkErrorHidesKey(t *testing.T) {
	c := New("clesecrete123", "fr-FR")
	req, _ := http.NewRequest("GET", "http://127.0.0.1:1/3/movie/1?api_key=clesecrete123", nil)
	_, err := c.do(req)
	if err == nil {
		t.Fatal("erreur attendue (port fermé)")
	}
	if strings.Contains(err.Error(), "clesecrete123") {
		t.Fatalf("clé dans l'erreur : %v", err)
	}
}
