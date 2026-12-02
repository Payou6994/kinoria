package play

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"kinoria/internal/source"
)

// ServeDirect relaie le fichier tel quel, avec l'en-tête Range pour les sauts.
// Les lecteurs natifs (AetherEngine) demandent des plages fermées « bytes=A-B » et vérifient la réponse :
// Kinoria renvoie exactement la plage demandée, même quand le fournisseur ignore la fin, répond depuis un autre
// octet ou en 200, et annonce toujours « Accept-Ranges: bytes » (le fournisseur y met « 0-TAILLE »).
func ServeDirect(w http.ResponseWriter, r *http.Request, src source.Source, t source.Ref) error {
	rng := r.Header.Get("Range")
	stream := src.Stream(t) // garde l'adresse du serveur de diffusion pour les reprises
	resp, err := stream.Open(r.Context(), rng)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	h := resp.Header
	slog.Debug("direct", "range", rng, "statut", resp.StatusCode, "content-range", h.Get("Content-Range"),
		"content-length", h.Get("Content-Length"))

	for _, k := range []string{"Content-Type", "Last-Modified", "ETag"} {
		if v := h.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "no-store")

	body, status := io.ReadCloser(resp.Body), resp.StatusCode
	from, to, ranged := parseRange(rng)
	got, last, total := responseSpan(resp)
	if ranged && from < 0 && total == 0 && resp.StatusCode == http.StatusPartialContent {
		// « bytes=-N » (fin du fichier) : le fournisseur répond « Content-Range: bytes -N/TAILLE » avec d'autres
		// octets. On redemande la même fin en plage explicite, maintenant que la taille est connue.
		if size := contentRangeTotal(h.Get("Content-Range")); size > 0 {
			resp.Body.Close()
			start := max(size+from, 0)
			resp, err = stream.Open(r.Context(), fmt.Sprintf("bytes=%d-%d", start, size-1))
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			h, body, status = resp.Header, resp.Body, resp.StatusCode
			from, to = start, size-1
			got, last, total = responseSpan(resp)
		}
	}
	pos, end := int64(0), int64(-1) // plage à livrer (end < 0 : relais tel quel, sans reprise)
	defer func() { body.Close() }() // le corps change à chaque reprise
	switch {
	case status != http.StatusOK && status != http.StatusPartialContent:
		// Réponse d'erreur du fournisseur : son code seulement, jamais son corps (certains serveurs y recopient
		// l'adresse du flux, identifiants du compte compris).
		w.Header().Del("Content-Type")
		w.Header().Del("Content-Length")
		http.Error(w, fmt.Sprintf("le fournisseur refuse la lecture (HTTP %d)", status), status)
		return nil
	case total <= 0:
		// Taille inconnue : relayée telle quelle.
		for _, k := range []string{"Content-Length", "Content-Range"} {
			if v := h.Get(k); v != "" {
				w.Header().Set(k, v)
			}
		}
	case !ranged:
		w.Header().Set("Content-Length", strconv.FormatInt(last-got+1, 10))
		status = http.StatusOK
		if got != 0 {
			return fmt.Errorf("le fournisseur répond à partir de l'octet %d sans qu'on le demande", got)
		}
		pos, end = 0, last
	default:
		if from < 0 { // suffixe « bytes=-N » : les N derniers octets
			from, to = max(total+from, 0), total-1
		}
		if from >= total {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return nil
		}
		if got > from {
			return fmt.Errorf("le fournisseur répond à partir de l'octet %d au lieu de %d", got, from)
		}
		if got < from {
			slog.Warn("direct : le fournisseur ignore la position demandée", "range", rng, "depuis", got)
			if _, err := io.CopyN(io.Discard, body, from-got); err != nil {
				return err
			}
		}
		end = last
		if to >= 0 && to < end {
			end = to
		}
		pos = from
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, end, total))
		w.Header().Set("Content-Length", strconv.FormatInt(end-from+1, 10))
		status = http.StatusPartialContent
	}
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return nil
	}
	if end < 0 {
		_, err = io.Copy(w, body)
		if errors.Is(err, context.Canceled) || r.Context().Err() != nil {
			return nil
		}
		return err
	}
	// Le fournisseur coupe parfois une réponse en cours (une seule connexion, une autre requête arrive) :
	// on reprend là où il s'est arrêté, pour que le lecteur reçoive bien tous les octets annoncés.
	for tries := 0; ; tries++ {
		n, err := io.Copy(w, io.LimitReader(body, end-pos+1))
		pos += n
		if pos > end || r.Context().Err() != nil {
			return nil
		}
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		if tries == directRetries {
			return err
		}
		slog.Warn("direct : réponse du fournisseur coupée, reprise", "octet", pos, "err", err)
		RecordRelay(RelayEvent{Kind: EventVODCut})
		body.Close() // une seule connexion : l'ancienne est fermée avant de redemander la suite
		if !resumeWait(r.Context(), tries) {
			return nil
		}
		resp, err := stream.Open(r.Context(), fmt.Sprintf("bytes=%d-%d", pos, end))
		if err != nil {
			return err
		}
		if first, _, _ := responseSpan(resp); resp.StatusCode != http.StatusPartialContent || first != pos {
			resp.Body.Close()
			return fmt.Errorf("reprise refusée par le fournisseur (statut %d)", resp.StatusCode)
		}
		body = resp.Body
	}
}

// directRetries : reprises au plus quand le fournisseur coupe une réponse en cours.
const directRetries = 5

// resumeBackoff : attente avant la reprise n° tries (0, 1…) d'une réponse coupée : le fournisseur libère la connexion
// coupée avant d'accepter la suivante.
var resumeBackoff = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}

// resumeWait attend avant une reprise ; faux si la lecture a été abandonnée entre-temps.
func resumeWait(ctx context.Context, tries int) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(resumeBackoff[min(tries, len(resumeBackoff)-1)]):
		return true
	}
}

// parseRange lit une plage simple « bytes=A-B », « bytes=A- » (to = -1) ou « bytes=-N » (from = -N, to = -1).
// ok est faux sans en-tête, pour plusieurs plages ou une valeur illisible.
func parseRange(h string) (from, to int64, ok bool) {
	s, found := strings.CutPrefix(strings.TrimSpace(h), "bytes=")
	if !found || strings.Contains(s, ",") {
		return 0, 0, false
	}
	a, b, found := strings.Cut(s, "-")
	if !found {
		return 0, 0, false
	}
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" {
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, false
		}
		return -n, -1, true
	}
	from, err := strconv.ParseInt(a, 10, 64)
	if err != nil || from < 0 {
		return 0, 0, false
	}
	if b == "" {
		return from, -1, true
	}
	to, err = strconv.ParseInt(b, 10, 64)
	if err != nil || to < from {
		return 0, 0, false
	}
	return from, to, true
}

// responseSpan rend la plage réellement envoyée par le fournisseur (premier et dernier octet) et la taille totale
// (0 si inconnue). Une réponse 200 couvre le fichier entier, même quand le fournisseur y joint un Content-Range.
func responseSpan(resp *http.Response) (first, last, total int64) {
	length, _ := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64)
	cr := resp.Header.Get("Content-Range")
	total = contentRangeTotal(cr)
	if resp.StatusCode == http.StatusOK {
		if length > 0 {
			total = length
		}
		return 0, total - 1, total
	}
	span, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(cr), "bytes "), "/")
	a, b, found := strings.Cut(span, "-")
	first, err1 := strconv.ParseInt(strings.TrimSpace(a), 10, 64)
	last, err2 := strconv.ParseInt(strings.TrimSpace(b), 10, 64)
	if !found || err1 != nil || err2 != nil || total <= 0 {
		return 0, 0, 0
	}
	return first, last, total
}
