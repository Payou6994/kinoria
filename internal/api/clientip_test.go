package api

import (
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	cases := []struct{ remote, xff, want string }{
		{"203.0.113.9:5000", "1.2.3.4", "203.0.113.9"},                // straight from the Internet: header ignored
		{"172.17.0.1:5000", "", "172.17.0.1"},                         // local network without a proxy
		{"172.17.0.1:5000", "198.51.100.7", "198.51.100.7"},           // reverse proxy
		{"172.17.0.1:5000", "6.6.6.6, 198.51.100.7", "198.51.100.7"},  // forged address on the left, ignored
		{"172.17.0.1:5000", "198.51.100.7, 10.0.0.2", "198.51.100.7"}, // two proxies
		{"172.17.0.1:5000", "192.168.1.20", "192.168.1.20"},           // device on the local network
		{"172.17.0.1:5000", "n'importe quoi, 198.51.100.7", "198.51.100.7"},
		{"127.0.0.1:5000", "198.51.100.7", "198.51.100.7"}, // proxy on the machine itself
		{"192.168.1.30:5000", "6.6.6.6", "192.168.1.30"},   // device of the local network: not believed
		{"10.0.0.8:5000", "198.51.100.7", "10.0.0.8"},      // idem
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := clientIP(r); got != c.want {
			t.Errorf("%s + %q: %s, want %s", c.remote, c.xff, got, c.want)
		}
	}
}

// A proxy that adds a second header line instead of extending the first: the line it wrote (the last) is believed.
func TestClientIPSeveralHeaderLines(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "172.17.0.1:5000"
	r.Header.Add("X-Forwarded-For", "6.6.6.6")
	r.Header.Add("X-Forwarded-For", "198.51.100.7")
	if got := clientIP(r); got != "198.51.100.7" {
		t.Fatalf("got %s", got)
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
			t.Errorf("maskURL(%q) = %q, want %q", in, got, want)
		}
	}
}
