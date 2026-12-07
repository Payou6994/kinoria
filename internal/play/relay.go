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

// relay is a small HTTP server on the loopback: ffmpeg reads the movie from it instead of calling the source directly.
// Kinoria thus keeps control of each partial request (Range): log of what the provider answers,
// position headers completed when missing, and no more token on ffmpeg's command line.
type relay struct {
	once sync.Once
	base string
	err  error

	mu      sync.Mutex
	targets map[string]*relayTarget
}

type relayTarget struct {
	stream source.Stream // keeps the source session between partial requests (seeks)
	ref    source.Ref    // what is played (audio tap of episodes, tap.go)

	mu   sync.Mutex
	size int64 // total file size, learnt from a source response (0: unknown)
}

func (rl *relay) start() error {
	rl.once.Do(func() {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			rl.err = err
			return
		}
		rl.base = "http://" + ln.Addr().String() + "/"
		// No write timeout: a movie stream lasts hours; header timeout against slow connections.
		srv := &http.Server{Handler: rl, ReadHeaderTimeout: 10 * time.Second}
		go func() { _ = srv.Serve(ln) }()
	})
	return rl.err
}

// register returns the local address of a movie, valid until the end function is called.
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
	rl.targets[key] = &relayTarget{stream: src.Stream(target), ref: target}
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
			slog.Warn("relay: open refused", "range", rng, "err", err)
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
	slog.Info("relay", "range", rng, "status", resp.StatusCode, "content-range", h.Get("Content-Range"),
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
		// The provider sends the file from the start: ffmpeg would have to read everything again to reach the position.
		slog.Warn("relay: provider ignores the requested position", "range", rng)
	case status == http.StatusPartialContent && h.Get("Content-Range") == "" && size > 0:
		// Partial response without Content-Range: we fill it in, otherwise ffmpeg does not know where it is.
		end := size - 1
		if length > 0 {
			end = from + length - 1
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, end, size))
	}
	w.WriteHeader(status)
	off := from
	if status == http.StatusOK {
		off = 0 // whole file
	}
	out := tapWriter(t.ref, off, w) // the episode's audio heard on the way (tap.go)
	n, err := io.Copy(out, resp.Body)
	// Partial response cut midway by the provider: we request the rest (same connection freed first),
	// so that ffmpeg gets all the announced bytes without restarting playback itself.
	if status != http.StatusPartialContent || length <= 0 || r.Context().Err() != nil {
		return
	}
	pos, end := from+n, from+length-1
	body := resp.Body
	for tries := 0; pos <= end && tries < directRetries; tries++ {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		slog.Warn("relay: provider response cut, resuming", "byte", pos, "err", err)
		RecordRelay(RelayEvent{Kind: EventVODCut})
		body.Close()
		if !resumeWait(r.Context(), tries) {
			return
		}
		next, oerr := t.stream.Open(r.Context(), fmt.Sprintf("bytes=%d-%d", pos, end))
		if oerr != nil {
			slog.Warn("relay: resume impossible", "byte", pos, "err", oerr)
			return
		}
		if first, _, _ := responseSpan(next); next.StatusCode != http.StatusPartialContent || first != pos {
			next.Body.Close()
			slog.Warn("relay: resume refused by the provider", "status", next.StatusCode)
			return
		}
		body = next.Body
		var m int64
		m, err = io.Copy(out, io.LimitReader(body, end-pos+1))
		pos += m
	}
	body.Close()
}

// rangeStart reads the first requested byte in "bytes=N-…" (0 if missing or unreadable).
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

// contentRangeTotal reads the total size in "bytes A-B/TOTAL" (0 if unknown).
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
