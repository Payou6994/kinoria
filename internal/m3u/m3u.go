// Package m3u lit une liste de lecture M3U (ticket #28) comme source de Kinoria : chaînes de TV en direct et, quand
// la liste en contient (listes « m3u_plus » des serveurs Xtream), films. Une liste M3U ne décrit pas les séries
// épisode par épisode de façon fiable : elles ne sont pas importées.
package m3u

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"kinoria/internal/source"
)

// Entry : une entrée de la liste.
type Entry struct {
	Key      int64
	Name     string
	Group    string
	Logo     string
	EPGID    string
	URL      string
	IsMovie  bool
	IsSeries bool
}

// Client : une liste M3U, relue à chaque synchronisation et gardée en mémoire pour ouvrir les flux.
type Client struct {
	url, userAgent string
	http           *http.Client
	stream         *http.Client

	mu      sync.Mutex
	entries map[int64]Entry
	at      time.Time
}

// New prépare une liste M3U (adresse http(s), User-Agent facultatif).
func New(url, userAgent string) *Client {
	if userAgent == "" {
		userAgent = "Kinoria"
	}
	return &Client{url: url, userAgent: userAgent, http: &http.Client{Timeout: 2 * time.Minute},
		stream: &http.Client{Timeout: 0}}
}

func (c *Client) Kind() string { return "m3u" }

var attrRe = regexp.MustCompile(`([a-zA-Z0-9-]+)="([^"]*)"`)

// Parse lit une liste M3U étendue (#EXTINF avec attributs tvg-id, tvg-name, tvg-logo, group-title).
func Parse(r io.Reader) ([]Entry, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var out []Entry
	var cur *Entry
	first := true
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if first {
			line = strings.TrimPrefix(line, string(rune(0xFEFF))) // marque d'ordre des octets en tête de fichier
			first = false
		}
		switch {
		case line == "":
		case strings.HasPrefix(line, "#EXTINF"):
			e := Entry{}
			head, name, _ := strings.Cut(line, ",")
			// Les virgules peuvent aussi apparaître dans les attributs : le nom est après la dernière guillemet fermante.
			if i := strings.LastIndex(line, `",`); i >= 0 {
				head, name = line[:i+1], line[i+2:]
			}
			for _, m := range attrRe.FindAllStringSubmatch(head, -1) {
				switch strings.ToLower(m[1]) {
				case "tvg-id":
					e.EPGID = m[2]
				case "tvg-name":
					if strings.TrimSpace(name) == "" {
						name = m[2]
					}
				case "tvg-logo":
					e.Logo = m[2]
				case "group-title":
					e.Group = m[2]
				}
			}
			e.Name = strings.TrimSpace(name)
			cur = &e
		case strings.HasPrefix(line, "#"):
			// autres directives (#EXTM3U, #EXTGRP…) : ignorées
		default:
			if cur == nil {
				cur = &Entry{Name: path.Base(line)}
			}
			cur.URL = line
			cur.IsMovie = strings.Contains(line, "/movie/")
			cur.IsSeries = strings.Contains(line, "/series/")
			cur.Key = keyOf(line)
			out = append(out, *cur)
			cur = nil
		}
	}
	return out, sc.Err()
}

// keyOf : identifiant stable d'une entrée. Listes Xtream : le numéro du flux en fin d'adresse ; sinon une empreinte
// de l'adresse (sur 39 bits, voir store.SourceShift).
func keyOf(u string) int64 {
	base := path.Base(u)
	if i := strings.IndexByte(base, '.'); i > 0 {
		base = base[:i]
	}
	if n, err := strconv.ParseInt(base, 10, 64); err == nil && n > 0 && n < 1<<39 {
		return n
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(u))
	return int64(h.Sum64()&(1<<39-1)) | 1
}

// fetch lit la liste et la garde en mémoire.
func (c *Client) fetch(ctx context.Context) ([]Entry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return nil, errors.New("adresse de liste M3U invalide")
	}
	req.Header.Set("User-Agent", c.userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("liste M3U injoignable (%s)", req.URL.Host)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("liste M3U : HTTP %d", resp.StatusCode)
	}
	entries, err := Parse(resp.Body)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, errors.New("liste M3U vide ou illisible")
	}
	m := make(map[int64]Entry, len(entries))
	for _, e := range entries {
		m[e.Key] = e
	}
	c.mu.Lock()
	c.entries, c.at = m, time.Now()
	c.mu.Unlock()
	return entries, nil
}

// Count lit la liste et rend son nombre d'entrées (essai depuis l'administration).
func (c *Client) Count(ctx context.Context) (int, error) {
	es, err := c.fetch(ctx)
	return len(es), err
}

// Each : films de la liste (séries non importées, voir le paquet).
func (c *Client) Each(ctx context.Context, kind string, fn func([]source.Item, int) error) error {
	if kind != "movie" {
		return fn(nil, 0)
	}
	entries, err := c.fetch(ctx)
	if err != nil {
		return err
	}
	var items []source.Item
	for _, e := range entries {
		if !e.IsMovie {
			continue
		}
		items = append(items, source.Item{Key: e.Key, Name: e.Name, Category: e.Group, Poster: e.Logo, Container: containerOf(e.URL)})
	}
	return fn(items, len(items))
}

// Channels : entrées de la liste qui ne sont ni des films ni des séries.
func (c *Client) Channels(ctx context.Context) ([]source.Channel, error) {
	entries, err := c.fetch(ctx)
	if err != nil {
		return nil, err
	}
	var out []source.Channel
	for i, e := range entries {
		if e.IsMovie || e.IsSeries {
			continue
		}
		out = append(out, source.Channel{Key: e.Key, Num: i + 1, Name: e.Name, Logo: e.Logo, EPGID: e.EPGID, Category: e.Group})
	}
	return out, nil
}

func containerOf(u string) string {
	ext := strings.TrimPrefix(path.Ext(strings.SplitN(u, "?", 2)[0]), ".")
	if ext == "" {
		return "ts"
	}
	return strings.ToLower(ext)
}

func (c *Client) Versions(context.Context, int64) ([]source.Version, error) { return nil, nil }

func (c *Client) Tech(context.Context, int64, int64) (source.Tech, error) {
	return source.Tech{}, errors.New("pas de fiche technique dans une liste M3U")
}

func (c *Client) Episodes(context.Context, int64) ([]source.Episode, error) {
	return nil, errors.New("pas de séries dans une liste M3U")
}

// entry retrouve une entrée par son identifiant (la liste est relue si besoin, après un redémarrage).
func (c *Client) entry(ctx context.Context, key int64) (Entry, error) {
	c.mu.Lock()
	e, ok := c.entries[key]
	fresh := time.Since(c.at) < time.Hour
	c.mu.Unlock()
	if ok {
		return e, nil
	}
	if fresh {
		return Entry{}, errors.New("flux absent de la liste M3U")
	}
	if _, err := c.fetch(ctx); err != nil {
		return Entry{}, err
	}
	c.mu.Lock()
	e, ok = c.entries[key]
	c.mu.Unlock()
	if !ok {
		return Entry{}, errors.New("flux absent de la liste M3U")
	}
	return e, nil
}

type stream struct {
	c   *Client
	key int64
}

func (c *Client) Stream(ref source.Ref) source.Stream {
	k, _ := strconv.ParseInt(ref.ID, 10, 64)
	return stream{c, k}
}

func (s stream) Open(ctx context.Context, rangeHeader string) (*http.Response, error) {
	e, err := s.c.entry(ctx, s.key)
	if err != nil {
		return nil, err
	}
	if isHLS(e.URL) {
		return s.c.openHLS(ctx, e.URL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", s.c.userAgent)
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	resp, err := s.c.stream.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("flux M3U injoignable (%s)", req.URL.Host)
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable ||
		resp.StatusCode == 458 || resp.StatusCode == 509:
		resp.Body.Close()
		return nil, source.ErrBusy
	case resp.StatusCode >= 300:
		resp.Body.Close()
		return nil, source.Unavailable{Msg: fmt.Sprintf("flux M3U : HTTP %d", resp.StatusCode)}
	}
	return resp, nil
}

// Image relaie une image de la liste (logos).
func (c *Client) Image(ctx context.Context, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, errors.New("image injoignable")
	}
	if resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("image : HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

// isHLS : chaîne diffusée en HLS (liste de segments .m3u8), courant dans les listes publiques.
func isHLS(u string) bool {
	return strings.Contains(strings.ToLower(strings.SplitN(u, "?", 2)[0]), ".m3u8")
}

// openHLS lit une chaîne HLS avec ffmpeg et la rend en flux MPEG-TS continu (sans réencodage), comme une chaîne
// Xtream : le relais commun et les lecteurs la lisent de la même façon. Fermer le corps arrête ffmpeg.
func (c *Client) openHLS(ctx context.Context, u string) (*http.Response, error) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, errors.New("ffmpeg absent : chaînes HLS de la liste M3U illisibles")
	}
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, bin, "-hide_banner", "-loglevel", "error", "-nostdin", // #nosec G204 -- adresse de la liste choisie par l'administrateur, passée en argument (pas de shell)
		"-user_agent", c.userAgent, "-i", u, "-map", "0", "-c", "copy", "-f", "mpegts", "pipe:1")
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{w: &stderr, n: 2000}
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	// Premier octet attendu avant de rendre la main : une chaîne morte (403, 404) est signalée tout de suite.
	br := bufio.NewReaderSize(out, 64<<10)
	if _, err := br.Peek(1); err != nil {
		cancel()
		_ = cmd.Wait()
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "403") {
			return nil, source.Unavailable{Msg: "flux M3U : HTTP 403"}
		}
		if strings.Contains(msg, "404") {
			return nil, source.Unavailable{Msg: "flux M3U : HTTP 404"}
		}
		return nil, source.Unavailable{Msg: "chaîne HLS illisible"}
	}
	body := &procBody{Reader: br, cancel: cancel, cmd: cmd}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"video/mp2t"}}, Body: body}, nil
}

type procBody struct {
	io.Reader
	cancel context.CancelFunc
	cmd    *exec.Cmd
	once   sync.Once
}

func (p *procBody) Close() error {
	p.once.Do(func() {
		p.cancel()
		_ = p.cmd.Wait()
	})
	return nil
}

// limitedWriter garde les n premiers octets écrits (sortie d'erreur de ffmpeg).
type limitedWriter struct {
	w io.Writer
	n int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := min(len(p), l.n)
		_, _ = l.w.Write(p[:k])
		l.n -= k
	}
	return len(p), nil
}
