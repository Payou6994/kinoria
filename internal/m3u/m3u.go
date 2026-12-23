// Package m3u reads an M3U playlist as a Kinoria source: live TV channels and, when the playlist
// contains them ("m3u_plus" playlists from Xtream servers), movies. An M3U playlist does not reliably describe
// series episode by episode: they are not imported.
package m3u

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"kinoria/internal/source"
)

// Entry: an entry of the playlist.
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

// Client: an M3U playlist, re-read at each sync and kept in memory to open streams.
type Client struct {
	url, userAgent string
	http           *http.Client
	stream         *http.Client
	// public: streams and logos on another host than the playlist's: the addresses come from a third party, they must
	// not make the server probe its own network.
	public *http.Client

	mu      sync.Mutex
	entries map[int64]Entry
	at      time.Time
}

// New prepares an M3U playlist (http(s) address, optional User-Agent).
func New(url, userAgent string) *Client {
	if userAgent == "" {
		userAgent = "Kinoria"
	}
	return &Client{url: url, userAgent: userAgent, http: &http.Client{Transport: source.ProviderTransport(url), Timeout: 2 * time.Minute},
		stream: source.ProviderClient(url), public: source.PublicStreamClient()}
}

func (c *Client) Kind() string { return "m3u" }

var attrRe = regexp.MustCompile(`([a-zA-Z0-9-]+)="([^"]*)"`)

// Parse reads an extended M3U playlist (#EXTINF with tvg-id, tvg-name, tvg-logo, group-title attributes).
func Parse(r io.Reader) ([]Entry, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var out []Entry
	var cur *Entry
	first := true
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if first {
			line = strings.TrimPrefix(line, string(rune(0xFEFF))) // byte order mark at the start of the file
			first = false
		}
		switch {
		case line == "":
		case strings.HasPrefix(line, "#EXTINF"):
			e := Entry{}
			head, name, _ := strings.Cut(line, ",")
			// Commas may also appear in attributes: the name comes after the last closing quote.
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
			// other directives (#EXTM3U, #EXTGRP…): ignored
		default:
			if cur == nil {
				cur = &Entry{Name: path.Base(line)}
			}
			cur.URL = line
			cur.IsMovie = strings.Contains(line, "/movie/")
			cur.IsSeries = strings.Contains(line, "/series/")
			cur.Key = keyOf(line)
			if cur.IsMovie || cur.IsSeries {
				// Movies and series in their own key range: in an Xtream-style playlist, /movie/…/123.mkv and
				// /live/…/123.ts carry the same number and overwrote each other.
				cur.Key |= vodKeyBit
			}
			out = append(out, *cur)
			cur = nil
		}
	}
	return out, sc.Err()
}

// vodKeyBit: added to the keys of movies and series (keyOf stays under 39 bits, store.SourceShift leaves 40).
const vodKeyBit = 1 << 39

// keyOf: stable id of an entry. Xtream playlists: the stream number at the end of the address; otherwise a hash
// of the address (39 bits, see store.SourceShift).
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

// maxList: largest playlist read.
const maxList = 512 << 20

// fetch reads the playlist and keeps it in memory.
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
	entries, err := Parse(source.Capped(resp.Body, maxList))
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, errors.New("liste M3U vide ou illisible")
	}
	m := make(map[int64]Entry, len(entries))
	collisions := 0
	for _, e := range entries {
		if old, ok := m[e.Key]; ok && old.URL != e.URL {
			collisions++ // two addresses, same key: the first one is kept (the second could not be told apart)
			continue
		}
		m[e.Key] = e
	}
	if collisions > 0 {
		slog.Warn("m3u: entries with the same key ignored", "playlist", maskedHost(c.url), "count", collisions)
	}
	c.mu.Lock()
	c.entries, c.at = m, time.Now()
	c.mu.Unlock()
	return entries, nil
}

// Count reads the playlist and returns its number of entries (test from the administration).
func (c *Client) Count(ctx context.Context) (int, error) {
	es, err := c.fetch(ctx)
	return len(es), err
}

// Each: movies of the playlist (series not imported, see the package).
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

// Channels: playlist entries that are neither movies nor series.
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

// entry finds an entry by its id (the playlist is re-read if needed, after a restart).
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
	c         *Client
	key       int64
	timeshift bool // replay asked: an M3U playlist has no archive
}

func (c *Client) Stream(ref source.Ref) source.Stream {
	k, _ := strconv.ParseInt(ref.ID, 10, 64)
	return stream{c, k, ref.Kind == "timeshift"}
}

func (s stream) Open(ctx context.Context, rangeHeader string) (*http.Response, error) {
	if s.timeshift {
		return nil, source.Unavailable{Msg: "pas d'archive pour les chaînes d'une liste M3U"}
	}
	e, err := s.c.entry(ctx, s.key)
	if err != nil {
		return nil, err
	}
	if !source.HTTPURL(e.URL) {
		return nil, source.Unavailable{Msg: "flux M3U : seules les adresses http et https sont lues"}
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
	resp, err := s.c.clientFor(e.URL, s.c.stream).Do(req)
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
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable:
		return resp, nil // past the end of the file: the player recovers with the size it carries
	case resp.StatusCode >= 300:
		resp.Body.Close()
		return nil, source.Unavailable{Msg: fmt.Sprintf("flux M3U : HTTP %d", resp.StatusCode)}
	}
	return resp, nil
}

// clientFor: the playlist's own host may be on the local network (a relay next to Kinoria); any other host is reached
// only on public addresses.
func (c *Client) clientFor(u string, own *http.Client) *http.Client {
	if source.SameHost(u, c.url) {
		return own
	}
	return c.public
}

// Image relays an image from the playlist (logos).
func (c *Client) Image(ctx context.Context, u string) (*http.Response, error) {
	if !source.HTTPURL(u) {
		return nil, errors.New("image : seules les adresses http et https sont lues")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	resp, err := c.clientFor(u, c.http).Do(req)
	if err != nil {
		return nil, errors.New("image injoignable")
	}
	if resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("image : HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

// isHLS: channel broadcast as HLS (.m3u8 segment playlist), common in public playlists.
func isHLS(u string) bool {
	return strings.Contains(strings.ToLower(strings.SplitN(u, "?", 2)[0]), ".m3u8")
}

// openHLS reads an HLS channel with ffmpeg and returns it as a continuous MPEG-TS stream (no re-encoding), like an
// Xtream channel: the shared relay and the players read it the same way. Closing the body stops ffmpeg.
func (c *Client) openHLS(ctx context.Context, u string) (*http.Response, error) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, errors.New("ffmpeg absent : chaînes HLS de la liste M3U illisibles")
	}
	// ffmpeg makes its own requests (playlist, segments, redirects): they go through a proxy that refuses the local
	// network, as clientFor does for the other channels.
	proxy, err := source.GuardedProxy(c.url)
	if err != nil {
		return nil, err
	}
	ctx, stop := context.WithCancel(ctx)
	cancel := func() { stop(); proxy.Close() }
	cmd := exec.CommandContext(ctx, bin, "-hide_banner", "-loglevel", "error", "-nostdin", // #nosec G204 -- playlist address chosen by the administrator, passed as an argument (no shell)
		"-user_agent", c.userAgent,
		// Only the network protocols HLS needs: an entry of a third-party playlist must not reach files or other
		// ffmpeg protocols.
		"-protocol_whitelist", "http,https,httpproxy,tcp,tls,crypto", "-i", u, "-map", "0", "-c", "copy", "-f", "mpegts", "pipe:1")
	cmd.Env = proxyEnv(os.Environ(), proxy.URL)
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
	// Wait for the first byte before returning: a dead channel (403, 404) is reported right away.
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

// proxyEnv returns env with proxy as the only way out for ffmpeg (which reads http_proxy for https as well).
func proxyEnv(env []string, proxy string) []string {
	out := make([]string, 0, len(env)+1)
	for _, v := range env {
		k, _, _ := strings.Cut(v, "=")
		if k = strings.ToLower(k); k != "http_proxy" && k != "https_proxy" && k != "no_proxy" && k != "all_proxy" {
			out = append(out, v)
		}
	}
	return append(out, "http_proxy="+proxy)
}

type procBody struct {
	io.Reader
	cancel func()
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

// limitedWriter keeps the first n bytes written (ffmpeg's error output).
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

// maskedHost: the playlist's host only (its address may hold credentials).
func maskedHost(u string) string {
	if p, err := url.Parse(u); err == nil {
		return p.Host
	}
	return "?"
}
