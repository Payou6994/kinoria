package api

import (
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	cases := []struct{ remote, xff, want string }{
		{"203.0.113.9:5000", "1.2.3.4", "203.0.113.9"},                // direct depuis Internet : en-tête ignoré
		{"172.17.0.1:5000", "", "172.17.0.1"},                         // réseau local sans proxy
		{"172.17.0.1:5000", "198.51.100.7", "198.51.100.7"},           // proxy inverse
		{"172.17.0.1:5000", "6.6.6.6, 198.51.100.7", "198.51.100.7"},  // adresse forgée à gauche, ignorée
		{"172.17.0.1:5000", "198.51.100.7, 10.0.0.2", "198.51.100.7"}, // deux proxys
		{"172.17.0.1:5000", "192.168.1.20", "192.168.1.20"},           // appareil du réseau local
		{"172.17.0.1:5000", "n'importe quoi, 198.51.100.7", "198.51.100.7"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := clientIP(r); got != c.want {
			t.Errorf("%s + %q : %s, attendu %s", c.remote, c.xff, got, c.want)
		}
	}
}

func TestMaskURL(t *testing.T) {
	cases := map[string]string{
		"":                                 "",
		"https://epg.example/guide.xml.gz": "https://epg.example/guide.xml.gz",
		"http://p.example/xmltv.php?username=jo&password=s3cret": "http://p.example/xmltv.php?password=%2A%2A%2A&username=%2A%2A%2A",
		"http://jo:s3cret@p.example/g.xml":                       "http://jo:%2A%2A%2A@p.example/g.xml",
	}
	for in, want := range cases {
		if got := maskURL(in); got != want {
			t.Errorf("maskURL(%q) = %q, attendu %q", in, got, want)
		}
	}
}
