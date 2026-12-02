package api

import (
	"net"
	"net/http"
	"strings"
)

// clientIP returns the device address. Behind a reverse proxy (request coming from a private or local address),
// we take the one it passes in X-Forwarded-For; a request coming straight from the Internet cannot choose its
// address this way.
//
// X-Forwarded-For is read from right to left: each proxy appends the address that contacted it, and whatever
// the device may have written itself stays on the left. The first public address starting from the right is thus
// the one the proxy closest to the Internet saw (otherwise, on the local network, the rightmost one).
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip != nil && (ip.IsLoopback() || ip.IsPrivate()) {
		if f := r.Header.Get("X-Forwarded-For"); f != "" {
			var local string
			parts := strings.Split(f, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				a := net.ParseIP(strings.TrimSpace(parts[i]))
				if a == nil {
					break // unreadable address: what is on the left is not trustworthy
				}
				if !a.IsLoopback() && !a.IsPrivate() {
					return a.String()
				}
				if local == "" {
					local = a.String()
				}
			}
			if local != "" {
				return local
			}
		}
		if x := strings.TrimSpace(r.Header.Get("X-Real-IP")); net.ParseIP(x) != nil {
			return x
		}
	}
	return host
}
