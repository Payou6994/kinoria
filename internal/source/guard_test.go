package source

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// A provider on the Internet cannot send the server to its own network (redirect, playlist); one the administrator
// chose on the local network can use it.
func TestProviderClientGuardsLocalNetwork(t *testing.T) {
	hit := false
	local := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer local.Close()
	_, err := ProviderClient("http://203.0.113.7:8080/x").Get(local.URL)
	if !errors.Is(err, ErrLocalAddress) || hit {
		t.Fatalf("public provider: %v, reached %v", err, hit)
	}
	other := strings.Replace(local.URL, "127.0.0.1", "localhost", 1)
	for name, c := range map[string]struct{ own, target string }{
		"own host":                       {local.URL, local.URL},
		"other host of a local provider": {"http://192.168.1.5:8080", other},
	} {
		hit = false
		resp, err := ProviderClient(c.own).Get(c.target)
		if err != nil || !hit {
			t.Fatalf("%s: %v", name, err)
		}
		resp.Body.Close()
	}
}

// The proxy given to ffmpeg applies the same rule to plain and to encrypted addresses.
func TestGuardedProxy(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "plain") }))
	defer plain.Close()
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "secure") }))
	defer secure.Close()
	get := func(own, target string) (string, error) {
		p, err := GuardedProxy(own)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		u, _ := url.Parse(p.URL)
		tr := secure.Client().Transport.(*http.Transport).Clone()
		tr.Proxy = http.ProxyURL(u)
		defer tr.CloseIdleConnections()
		resp, err := (&http.Client{Transport: tr}).Get(target)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			return "", errors.New(resp.Status)
		}
		return string(b), nil
	}
	for target, want := range map[string]string{plain.URL: "plain", secure.URL: "secure"} {
		if got, err := get(target, target); err != nil || got != want {
			t.Errorf("own host %s: %q %v", target, got, err)
		}
		if got, err := get("http://203.0.113.7", target); err == nil {
			t.Errorf("public provider reached %s: %q", target, got)
		}
	}
}

func TestCapped(t *testing.T) {
	if b, err := io.ReadAll(Capped(strings.NewReader("12345"), 5)); err != nil || string(b) != "12345" {
		t.Fatalf("within the limit: %q %v", b, err)
	}
	if _, err := io.ReadAll(Capped(bytes.NewReader(make([]byte, 6)), 5)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("beyond the limit: %v", err)
	}
}
