package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTranslatedErrors(t *testing.T) {
	h := translated(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ok" {
			_, _ = w.Write([]byte("données"))
			return
		}
		http.Error(w, "ce nom de profil est déjà pris", http.StatusConflict)
	}))
	get := func(path, lang string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		if lang != "" {
			r.Header.Set("Accept-Language", lang)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := get("/x", "en"); w.Code != http.StatusConflict || strings.TrimSpace(w.Body.String()) != "this profile name is already taken" {
		t.Fatalf("anglais : %d %q", w.Code, w.Body.String())
	}
	if w := get("/x", "fr-FR,fr;q=0.9"); !strings.Contains(w.Body.String(), "déjà pris") {
		t.Fatalf("français : %q", w.Body.String())
	}
	if w := get("/ok", "en"); w.Code != http.StatusOK || w.Body.String() != "données" {
		t.Fatalf("réponse réussie modifiée : %d %q", w.Code, w.Body.String())
	}
}

func TestTranslatePattern(t *testing.T) {
	saved := patternsEN
	defer func() { patternsEN = saved }()
	patternsEN = append(patternsEN, pattern(`essai (\d+) : (.+)`, "test $1: $2"))
	if got := translateEN("essai 3 : erreur interne"); got != "test 3: internal error" {
		t.Fatalf("modèle : %q", got)
	}
	if got := translateEN("inconnu"); got != "inconnu" {
		t.Fatalf("message inconnu : %q", got)
	}
}
