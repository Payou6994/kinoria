package api

import (
	_ "embed"
	"net/http"
	"strings"
)

// Documentation de l'API (OpenAPI 3.1), servie telle quelle à /api/openapi.yaml. Le test TestOpenAPICoversRoutes
// vérifie que chaque route déclarée dans New y figure.

//go:embed openapi.yaml
var openapiSpec []byte

// apiVersion est la version de l'API publique, annoncée dans l'en-tête Kinoria-API-Version de chaque réponse /api/.
const apiVersion = "1"

func openapi(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(openapiSpec)
}

// versioned annonce la version de l'API sur les réponses /api/.
func versioned(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Kinoria-API-Version", apiVersion)
		}
		next.ServeHTTP(w, r)
	})
}
