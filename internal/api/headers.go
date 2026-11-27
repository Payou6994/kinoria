package api

import "net/http"

// contentPolicy : ce que l'interface a le droit de charger. Images : TMDb et fournisseur (adresses variées) ; vidéo :
// flux du serveur ; cadre : lecteur YouTube des bandes-annonces ; aucun script ni style venu d'ailleurs, et la page ne
// peut pas être affichée dans le cadre d'un autre site.
const contentPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https: http:; " +
	"media-src 'self' blob:; font-src 'self' data:; connect-src 'self'; frame-src https://www.youtube-nocookie.com; " +
	"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

// securityHeaders ajoute les en-têtes de sécurité à toutes les réponses (les relais d'images posent la leur, plus
// stricte, par-dessus).
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", contentPolicy)
		next.ServeHTTP(w, r)
	})
}
