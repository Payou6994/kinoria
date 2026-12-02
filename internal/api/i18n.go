package api

import (
	"bytes"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// Server messages in English (ticket #20). Messages are written in French in the code; the UI sends its language
// (Accept-Language header of /api calls). In English, translated translates the body of plain-text error
// responses (http.Error) using messagesEN (exact text) then patternsEN (messages with variable values); a message
// missing from both stays in French. Readable texts in JSON responses go through tr.

// lang: language requested by the UI (en; fr by default). Only the first language of the header counts.
func lang(r *http.Request) string {
	h := strings.ToLower(strings.TrimSpace(r.Header.Get("Accept-Language")))
	if strings.HasPrefix(h, "en") {
		return "en"
	}
	return "fr"
}

// tr: readable text of a JSON response in the request's language.
func tr(r *http.Request, fr string) string {
	if lang(r) != "en" {
		return fr
	}
	return translateEN(fr)
}

// translateEN: English translation of a message (exact text, then patterns), otherwise the French.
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

// translatePart: variable part of a message, translated while keeping the surrounding spaces.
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
	en string // $1, $2…: variable parts (translated in turn if they are known)
}

// pattern: the regexp covers the whole message, line breaks included (ffmpeg error output).
func pattern(re, en string) patternEN { return patternEN{regexp.MustCompile("(?s)^" + re + "$"), en} }

// translated: in English, translates the body of plain-text error responses. Successful responses (video
// streams included) pass through without being held.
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
	holding bool // plain-text error response: body held to be translated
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

// Unwrap: http.ResponseController (stream flushing, deadlines) reaches the original writer.
func (w *trWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *trWriter) Flush() {
	if w.holding {
		return
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
