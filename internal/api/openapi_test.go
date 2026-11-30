package api

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Chaque route déclarée dans New doit figurer dans la documentation OpenAPI (même chemin, même méthode).
func TestOpenAPICoversRoutes(t *testing.T) {
	src, err := os.ReadFile("api.go")
	if err != nil {
		t.Fatal(err)
	}
	spec := string(openapiSpec)
	routes := regexp.MustCompile(`mux\.HandleFunc\("([A-Z]+) (/[^"]+)"`).FindAllStringSubmatch(string(src), -1)
	if len(routes) < 70 {
		t.Fatalf("seulement %d routes trouvées dans api.go", len(routes))
	}
	for _, m := range routes {
		method, path := strings.ToLower(m[1]), m[2]
		i := strings.Index(spec, "\n  "+path+":\n")
		if i < 0 {
			t.Errorf("%s %s absente de openapi.yaml", m[1], path)
			continue
		}
		block := spec[i+1:]
		if j := regexp.MustCompile(`\n  /`).FindStringIndex(block); j != nil {
			block = block[:j[0]]
		}
		if !strings.Contains(block, "\n    "+method+":\n") {
			t.Errorf("%s %s : méthode absente de openapi.yaml", m[1], path)
		}
	}
}
