package api

import (
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"sync"
)

// Compression : les réponses JSON (l'accueil pèse plusieurs centaines de Ko) et les fichiers de l'interface (scripts,
// styles) partent compressés quand le navigateur l'accepte. Jamais les flux vidéo, images, sauvegardes ni l'APK : déjà
// compressés, lus par plages ou envoyés au fil de l'eau.

var gzipPool = sync.Pool{New: func() any {
	w, _ := gzip.NewWriterLevel(io.Discard, gzip.DefaultCompression)
	return w
}}

// compressible indique si la réponse à ce chemin gagne à être compressée.
func compressible(path string) bool {
	if strings.HasPrefix(path, "/api/") {
		for _, suffix := range []string{"/stream", "/logo", "/image", "/backup", "/restore"} {
			if strings.HasSuffix(path, suffix) {
				return false
			}
		}
		return true
	}
	if path == "/" || !strings.Contains(path[strings.LastIndex(path, "/")+1:], ".") {
		return true // pages de l'interface (index.html)
	}
	for _, ext := range []string{".js", ".css", ".html", ".svg", ".json", ".webmanifest"} {
		if strings.HasSuffix(path, ext) {
			return true
		}
	}
	return false
}

type gzipWriter struct {
	http.ResponseWriter
	gz      *gzip.Writer
	decided bool
	on      bool
}

// WriteHeader décide pour de bon : compression seulement pour un contenu texte non déjà encodé.
func (g *gzipWriter) WriteHeader(code int) {
	if !g.decided {
		g.decided = true
		h := g.Header()
		ct := h.Get("Content-Type")
		g.on = code != http.StatusNoContent && code != http.StatusNotModified && h.Get("Content-Encoding") == "" &&
			(strings.HasPrefix(ct, "text/") || strings.Contains(ct, "json") || strings.Contains(ct, "javascript") || strings.Contains(ct, "svg"))
		if g.on {
			h.Del("Content-Length")
			h.Set("Content-Encoding", "gzip")
			g.gz.Reset(g.ResponseWriter)
		}
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipWriter) Write(p []byte) (int, error) {
	if !g.decided {
		if g.Header().Get("Content-Type") == "" {
			g.Header().Set("Content-Type", http.DetectContentType(p))
		}
		g.WriteHeader(http.StatusOK)
	}
	if g.on {
		return g.gz.Write(p)
	}
	return g.ResponseWriter.Write(p)
}

// Unwrap laisse http.ResponseController atteindre la connexion (délais de lecture).
func (g *gzipWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

func compress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") || r.Header.Get("Range") != "" || !compressible(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Accept-Encoding")
		gz := gzipPool.Get().(*gzip.Writer)
		g := &gzipWriter{ResponseWriter: w, gz: gz}
		defer func() {
			if g.on {
				_ = gz.Close()
			}
			gzipPool.Put(gz)
		}()
		next.ServeHTTP(g, r)
	})
}
