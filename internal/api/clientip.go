package api

import (
	"net"
	"net/http"
	"strings"
)

// clientIP returns the device address. Behind a reverse proxy (request coming from the machine itself or from a Docker
// network, where proxies such as Pangolin, Traefik or Nginx Proxy Manager run next to Kinoria), we take the one it passes
// in X-Forwarded-For. A device of the local network (192.168.x, 10.x) talking to Kinoria directly is not believed: it
// could otherwise choose a new address at each attempt and get round the login limits; a
// request coming straight from the Internet cannot either.
//
// X-Forwarded-For is read from right to left: each proxy appends the address that contacted it, and whatever
// the device may have written itself stays on the left (on an earlier line, when the proxy adds one of its own). The first public address starting from the right is thus
// the one the proxy closest to the Internet saw (otherwise, on the local network, the rightmost one).
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip != nil && (ip.IsLoopback() || dockerNet.Contains(ip)) {
		if f := strings.Join(r.Header.Values("X-Forwarded-For"), ","); f != "" {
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

// dockerNet: Docker's default address range for its networks (172.17.0.0/16 and the next ones).
var dockerNet = func() *net.IPNet {
	_, n, _ := net.ParseCIDR("172.16.0.0/12")
	return n
}()
