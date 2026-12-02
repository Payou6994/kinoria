package api

import (
	"bytes"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// Messages du serveur en anglais (ticket #20). Les messages sont écrits en français dans le code ; l'interface envoie
// sa langue (en-tête Accept-Language des appels /api). En anglais, translated traduit le corps des réponses d'erreur
// en texte (http.Error) d'après messagesEN (texte exact) puis patternsEN (messages à valeurs variables) ; un message
// absent des deux reste en français. Les textes lisibles des réponses JSON passent par tr.

// lang : langue demandée par l'interface (en ; fr par défaut). Seule la première langue de l'en-tête compte.
func lang(r *http.Request) string {
	h := strings.ToLower(strings.TrimSpace(r.Header.Get("Accept-Language")))
	if strings.HasPrefix(h, "en") {
		return "en"
	}
	return "fr"
}

// tr : texte lisible d'une réponse JSON dans la langue de la requête.
func tr(r *http.Request, fr string) string {
	if lang(r) != "en" {
		return fr
	}
	return translateEN(fr)
}

// translateEN : traduction anglaise d'un message (texte exact, puis modèles), sinon le français.
func translateEN(fr string) string {
	msg := strings.TrimSpace(fr)
	if en, ok := messagesEN[msg]; ok {
		return en
	}
	for _, p := range patternsEN {
		if m := p.re.FindStringSubmatch(msg); m != nil {
			out := p.en
			for i := len(m) - 1; i >= 1; i-- {
				out = strings.ReplaceAll(out, "$"+strconv.Itoa(i), translatePart(m[i]))
			}
			return out
		}
	}
	return fr
}

// translatePart : partie variable d'un message, traduite en gardant les espaces qui l'entourent.
func translatePart(s string) string {
	core := strings.TrimSpace(s)
	if core == "" {
		return s
	}
	i := strings.Index(s, core)
	return s[:i] + translateEN(core) + s[i+len(core):]
}

type patternEN struct {
	re *regexp.Regexp
	en string // $1, $2… : parties variables (traduites à leur tour si elles sont connues)
}

// pattern : le motif couvre tout le message, retours à la ligne compris (sortie d'erreur de ffmpeg).
func pattern(re, en string) patternEN { return patternEN{regexp.MustCompile("(?s)^" + re + "$"), en} }

// translated : en anglais, traduit le corps des réponses d'erreur en texte. Les réponses réussies (flux vidéo
// compris) passent sans être retenues.
func translated(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if lang(r) != "en" {
			next.ServeHTTP(w, r)
			return
		}
		tw := &trWriter{ResponseWriter: w}
		next.ServeHTTP(tw, r)
		tw.finish()
	})
}

type trWriter struct {
	http.ResponseWriter
	status  int
	holding bool // réponse d'erreur en texte : corps retenu pour être traduit
	buf     bytes.Buffer
}

func (w *trWriter) WriteHeader(code int) {
	if w.status != 0 {
		return
	}
	w.status = code
	if code >= 400 && strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		w.holding = true
		return
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *trWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if w.holding {
		return w.buf.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

func (w *trWriter) finish() {
	if !w.holding {
		return
	}
	body := translateEN(w.buf.String())
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	w.Header().Del("Content-Length")
	w.ResponseWriter.WriteHeader(w.status)
	_, _ = w.ResponseWriter.Write([]byte(body))
}

// Unwrap : http.ResponseController (vidage des flux, délais) atteint l'écrivain d'origine.
func (w *trWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *trWriter) Flush() {
	if w.holding {
		return
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
