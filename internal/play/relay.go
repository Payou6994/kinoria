package play

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"kinoria/internal/source"
)

// relay est un petit serveur HTTP sur la boucle locale : ffmpeg y lit le film au lieu d'appeler la source directement.
// Kinoria garde ainsi la main sur chaque requête partielle (Range) : journal de ce que répond le fournisseur,
// en-têtes de position complétés quand ils manquent, et plus de jeton sur la ligne de commande de ffmpeg.
type relay struct {
	once sync.Once
	base string
	err  error

	mu      sync.Mutex
	targets map[string]*relayTarget
}

type relayTarget struct {
	stream source.Stream // garde la session de la source entre les requêtes partielles (sauts)

	mu   sync.Mutex
	size int64 // taille totale du fichier, apprise d'une réponse de la source (0 : inconnue)
}

func (rl *relay) start() error {
	rl.once.Do(func() {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			rl.err = err
			return
		}
		rl.base = "http://" + ln.Addr().String() + "/"
		// Pas de délai d'écriture : un flux de film dure des heures ; délai sur les en-têtes contre les connexions lentes.
		srv := &http.Server{Handler: rl, ReadHeaderTimeout: 10 * time.Second}
		go func() { _ = srv.Serve(ln) }()
	})
	return rl.err
}

// register rend l'adresse locale d'un film, valable jusqu'à l'appel de la fonction de fin.
func (rl *relay) register(src source.Source, target source.Ref) (string, func(), error) {
	if err := rl.start(); err != nil {
		return "", nil, err
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	key := hex.EncodeToString(b)
	rl.mu.Lock()
	if rl.targets == nil {
		rl.targets = map[string]*relayTarget{}
	}
	rl.targets[key] = &relayTarget{stream: src.Stream(target)}
	rl.mu.Unlock()
	return rl.base + key, func() {
		rl.mu.Lock()
		delete(rl.targets, key)
		rl.mu.Unlock()
	}, nil
}

func (rl *relay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rl.mu.Lock()
	t := rl.targets[strings.TrimPrefix(r.URL.Path, "/")]
	rl.mu.Unlock()
	if t == nil {
		http.NotFound(w, r)
		return
	}
	rng := r.Header.Get("Range")
	resp, err := t.stream.Open(r.Context(), rng)
	if err != nil {
		if r.Context().Err() == nil {
			slog.Warn("relais : ouverture refusée", "range", rng, "err", err)
		}
		code := http.StatusBadGateway
		if errors.Is(err, source.ErrBusy) {
			code = http.StatusServiceUnavailable
		}
		http.Error(w, err.Error(), code)
		return
	}
	defer resp.Body.Close()

	h := resp.Header
	slog.Info("relais", "range", rng, "statut", resp.StatusCode, "content-range", h.Get("Content-Range"),
		"content-length", h.Get("Content-Length"), "accept-ranges", h.Get("Accept-Ranges"))

	from := rangeStart(rng)
	length, _ := strconv.ParseInt(h.Get("Content-Length"), 10, 64)
	t.mu.Lock()
	if total := contentRangeTotal(h.Get("Content-Range")); total > 0 {
		t.size = total
	} else if resp.StatusCode == http.StatusOK && length > 0 {
		t.size = length
	}
	size := t.size
	t.mu.Unlock()

	for _, k := range []string{"Content-Type", "Content-Length", "Content-Range", "Last-Modified", "ETag"} {
		if v := h.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	w.Header().Set("Accept-Ranges", "bytes")
	status := resp.StatusCode
	switch {
	case status == http.StatusOK && from > 0:
		// Le fournisseur renvoie le fichier depuis le début : ffmpeg devrait tout relire pour atteindre la position.
		slog.Warn("relais : le fournisseur ignore la position demandée", "range", rng)
	case status == http.StatusPartialContent && h.Get("Content-Range") == "" && size > 0:
		// Réponse partielle sans Content-Range : on le complète, sinon ffmpeg ne sait pas où il se trouve.
		end := size - 1
		if length > 0 {
			end = from + length - 1
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, end, size))
	}
	w.WriteHeader(status)
	n, err := io.Copy(w, resp.Body)
	// Réponse partielle coupée en cours par le fournisseur : on redemande la suite (même connexion libérée d'abord),
	// pour que ffmpeg reçoive tous les octets annoncés sans relancer lui-même la lecture.
	if status != http.StatusPartialContent || length <= 0 || r.Context().Err() != nil {
		return
	}
	pos, end := from+n, from+length-1
	body := resp.Body
	for tries := 0; pos <= end && tries < directRetries; tries++ {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		slog.Warn("relais : réponse du fournisseur coupée, reprise", "octet", pos, "err", err)
		RecordRelay(RelayEvent{Kind: EventVODCut})
		body.Close()
		if !resumeWait(r.Context(), tries) {
			return
		}
		next, oerr := t.stream.Open(r.Context(), fmt.Sprintf("bytes=%d-%d", pos, end))
		if oerr != nil {
			slog.Warn("relais : reprise impossible", "octet", pos, "err", oerr)
			return
		}
		if first, _, _ := responseSpan(next); next.StatusCode != http.StatusPartialContent || first != pos {
			next.Body.Close()
			slog.Warn("relais : reprise refusée par le fournisseur", "statut", next.StatusCode)
			return
		}
		body = next.Body
		var m int64
		m, err = io.Copy(w, io.LimitReader(body, end-pos+1))
		pos += m
	}
	body.Close()
}

// rangeStart lit le premier octet demandé dans « bytes=N-… » (0 si absent ou illisible).
func rangeStart(h string) int64 {
	s, ok := strings.CutPrefix(strings.TrimSpace(h), "bytes=")
	if !ok {
		return 0
	}
	s, _, _ = strings.Cut(s, "-")
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// contentRangeTotal lit la taille totale dans « bytes A-B/TOTAL » (0 si inconnue).
func contentRangeTotal(h string) int64 {
	_, total, ok := strings.Cut(h, "/")
	if !ok {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(total), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
