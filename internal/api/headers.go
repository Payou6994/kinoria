package api

import "net/http"

// contentPolicy: what the UI is allowed to load. Images: TMDb and provider (various addresses); video:
// server streams; frame: YouTube player for trailers; no script or style from elsewhere, and the page cannot
// be displayed inside another site's frame.
const contentPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https: http:; " +
	"media-src 'self' blob:; font-src 'self' data:; connect-src 'self'; frame-src https://www.youtube-nocookie.com; " +
	"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

// securityHeaders adds the security headers to every response (image relays set their own, stricter one, on
// top).
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", contentPolicy)
		// Behind an HTTPS reverse proxy: the browser keeps to HTTPS for this name (one year). Sent over HTTPS only (a
		// browser ignores it over HTTP anyway); the address on the local network, in HTTP, is not concerned.
		if secureRequest(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}
