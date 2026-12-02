package api

import (
	"net"
	"net/http"
	"strings"
)

// clientIP renvoie l'adresse de l'appareil. Derrière un proxy inverse (requête venue d'une adresse privée ou locale),
// on prend celle qu'il transmet dans X-Forwarded-For ; une requête venue directement d'Internet ne peut pas choisir
// son adresse ainsi.
//
// X-Forwarded-For se lit de droite à gauche : chaque proxy ajoute à la fin l'adresse qui l'a contacté, et ce que
// l'appareil a pu écrire lui-même reste à gauche. La première adresse publique en partant de la droite est donc celle
// que le proxy le plus proche d'Internet a vue (sinon, sur le réseau local, la plus à droite).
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
					break // adresse illisible : ce qui est à gauche n'est pas fiable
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
