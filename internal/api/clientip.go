package api

import (
	"net"
	"net/http"
	"strings"
)

// clientIP renvoie l'adresse de l'appareil. Derrière un proxy inverse (requête venue d'une adresse privée ou locale),
// on prend celle qu'il transmet dans X-Forwarded-For ; une requête venue directement d'Internet ne peut pas choisir
// son adresse ainsi.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip != nil && (ip.IsLoopback() || ip.IsPrivate()) {
		if f := r.Header.Get("X-Forwarded-For"); f != "" {
			if first := strings.TrimSpace(strings.Split(f, ",")[0]); net.ParseIP(first) != nil {
				return first
			}
		}
		if x := strings.TrimSpace(r.Header.Get("X-Real-IP")); net.ParseIP(x) != nil {
			return x
		}
	}
	return host
}
