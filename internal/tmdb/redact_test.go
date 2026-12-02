package tmdb

import (
	"net/http"
	"strings"
	"testing"
)

// A network error must not contain the v3 key, sent in the address (api_key=…).
func TestNetworkErrorHidesKey(t *testing.T) {
	c := New("clesecrete123", "fr-FR")
	req, _ := http.NewRequest("GET", "http://127.0.0.1:1/3/movie/1?api_key=clesecrete123", nil)
	_, err := c.do(req)
	if err == nil {
		t.Fatal("error expected (closed port)")
	}
	if strings.Contains(err.Error(), "clesecrete123") {
		t.Fatalf("key in the error: %v", err)
	}
}
