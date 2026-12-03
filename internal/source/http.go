package source

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// StreamHeaderTimeout: longest wait for a provider's answer to a stream request (movie, episode, channel). Without
// it, a provider that accepts the connection but never answers kept the request, and the connection reservation
// that goes with it, until the server restarted (audit of 3 December 2026).
const StreamHeaderTimeout = 30 * time.Second

// StreamClient: HTTP client for the provider's streams. No overall timeout (a movie lasts hours), but a bounded wait
// for the answer's headers.
func StreamClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = StreamHeaderTimeout
	return &http.Client{Transport: t}
}

// ErrLocalAddress: an address given by a provider or a playlist that points at a local, private or reserved network.
var ErrLocalAddress = errors.New("adresse locale refusée")

// PublicOnly (net.Dialer.Control) refuses the connection to a local, private or reserved address, checked on the actual
// address when connecting (after redirects and name resolution): addresses coming from a provider or a playlist must not
// make the server probe its own network.
func PublicOnly(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return err
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() ||
		netip.MustParsePrefix("100.64.0.0/10").Contains(ip) { // CGNAT, Tailscale
		return ErrLocalAddress
	}
	return nil
}

// HTTPURL tells whether u is an http or https address with a host: the only kind a provider or a playlist may give.
func HTTPURL(u string) bool {
	p, err := url.Parse(strings.TrimSpace(u))
	return err == nil && (p.Scheme == "http" || p.Scheme == "https") && p.Host != ""
}

// PublicStreamClient: like StreamClient, but refusing local addresses (PublicOnly). For streams and images whose
// address comes from a third-party playlist rather than from the provider's own host.
func PublicStreamClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.DialContext = (&net.Dialer{Timeout: 10 * time.Second, Control: PublicOnly}).DialContext
	t.ResponseHeaderTimeout = StreamHeaderTimeout
	return &http.Client{Transport: t}
}

// SameHost tells whether two addresses are on the same host.
func SameHost(a, b string) bool {
	ua, err1 := url.Parse(a)
	ub, err2 := url.Parse(b)
	return err1 == nil && err2 == nil && ua.Hostname() != "" && strings.EqualFold(ua.Hostname(), ub.Hostname())
}
