package api

import (
	_ "embed"
	"net/http"
	"strings"
)

// API documentation (OpenAPI 3.1), served as is at /api/openapi.yaml. The TestOpenAPICoversRoutes test
// checks that every route declared in New appears in it.

//go:embed openapi.yaml
var openapiSpec []byte

// apiVersion is the public API version, announced in the Kinoria-API-Version header of every /api/ response.
const apiVersion = "1"

func openapi(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(openapiSpec)
}

// versioned announces the API version on /api/ responses.
func versioned(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Kinoria-API-Version", apiVersion)
		}
		next.ServeHTTP(w, r)
	})
}
