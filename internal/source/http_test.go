package source

import (
	"errors"
	"testing"
)

func TestHTTPURL(t *testing.T) {
	for u, want := range map[string]bool{
		"http://a.example/live/1.ts": true, "https://a.example/x.m3u8": true,
		"file:///etc/passwd": false, "tcp://10.0.0.1:80": false, "concat:a|b": false, "http://": false, "": false,
	} {
		if HTTPURL(u) != want {
			t.Errorf("HTTPURL(%q) = %v", u, !want)
		}
	}
}

func TestPublicOnly(t *testing.T) {
	for addr, local := range map[string]bool{
		"192.168.1.1:80": true, "10.0.0.5:443": true, "127.0.0.1:8080": true, "[::1]:80": true, "100.100.1.1:80": true,
		"169.254.1.1:80": true, "93.184.216.34:80": false,
	} {
		err := PublicOnly("tcp", addr, nil)
		if errors.Is(err, ErrLocalAddress) != local {
			t.Errorf("PublicOnly(%s) = %v", addr, err)
		}
	}
}
