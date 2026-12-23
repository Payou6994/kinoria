package play

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"kinoria/internal/source"
)

// ServeDirect relays the file as is, with the Range header for seeks.
// Native players (AetherEngine) request closed ranges "bytes=A-B" and check the response:
// Kinoria returns exactly the requested range, even when the provider ignores the end, answers from another
// byte or with a 200, and always announces "Accept-Ranges: bytes" (the provider puts "0-SIZE" there).
func ServeDirect(w http.ResponseWriter, r *http.Request, src source.Source, t source.Ref) error {
	rng := r.Header.Get("Range")
	stream := src.Stream(t) // keeps the streaming server address for resumes
	resp, err := stream.Open(r.Context(), rng)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	h := resp.Header
	slog.Debug("direct", "range", rng, "status", resp.StatusCode, "content-range", h.Get("Content-Range"),
		"content-length", h.Get("Content-Length"))

	for _, k := range []string{"Content-Type", "Last-Modified", "ETag"} {
		if v := h.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "no-store")

	body, status := guardStall(resp.Body), resp.StatusCode
	from, to, ranged := parseRange(rng)
	got, last, total := responseSpan(resp)
	if ranged && from < 0 && total == 0 && resp.StatusCode == http.StatusPartialContent {
		// "bytes=-N" (end of file): the provider answers "Content-Range: bytes -N/SIZE" with other
		// bytes. The same end is requested again as an explicit range, now that the size is known.
		if size := contentRangeTotal(h.Get("Content-Range")); size > 0 {
			resp.Body.Close()
			start := max(size+from, 0)
			resp, err = stream.Open(r.Context(), fmt.Sprintf("bytes=%d-%d", start, size-1))
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			h, body, status = resp.Header, guardStall(resp.Body), resp.StatusCode
			from, to = start, size-1
			got, last, total = responseSpan(resp)
		}
	}
	pos, end := int64(0), int64(-1) // range to deliver (end < 0: relayed as is, no resume)
	defer func() { body.Close() }() // the body changes at each resume
	switch {
	case status == http.StatusRequestedRangeNotSatisfiable:
		// Range past the end: the standard answer, with the size so the player can recover; no body.
		w.Header().Del("Content-Type")
		// Only a well-formed "bytes */SIZE" is relayed: anything else is dropped.
		if v := h.Get("Content-Range"); unsatisfiedRange.MatchString(v) {
			w.Header().Set("Content-Range", v)
		}
		w.WriteHeader(status)
		return nil
	case status != http.StatusOK && status != http.StatusPartialContent:
		// Error response from the provider: its status code only, never its body (some servers copy
		// the stream address into it, account credentials included).
		w.Header().Del("Content-Type")
		w.Header().Del("Content-Length")
		http.Error(w, fmt.Sprintf("le fournisseur refuse la lecture (HTTP %d)", status), status)
		return nil
	case total <= 0:
		// Unknown size: relayed as is.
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
		if from < 0 { // suffix "bytes=-N": the last N bytes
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
			slog.Warn("direct: provider ignores the requested position", "range", rng, "from", got)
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
	// The episode's audio is heard on the way (tap.go): pos is the first byte sent (0 for a whole or unknown file).
	out := tapWriter(t, pos, w)
	if end < 0 {
		// Unknown size: a clean end of the body cannot be told from a cut, but a broken connection can (read
		// error): resumed from the byte reached, as below.
		// Only from a whole-file answer: the start of a partial one of unknown size is not reliable.
		pos = 0
		for tries := 0; ; tries++ {
			n, err := io.Copy(out, body)
			pos += n
			if err == nil || errors.Is(err, context.Canceled) || r.Context().Err() != nil {
				return nil
			}
			if tries == directRetries || status != http.StatusOK {
				return err
			}
			slog.Warn("direct: provider response of unknown size cut, resuming", "byte", pos, "err", err)
			RecordRelay(RelayEvent{Kind: EventVODCut})
			body.Close()
			if !resumeWait(r.Context(), tries) {
				return nil
			}
			resp, err := stream.Open(r.Context(), fmt.Sprintf("bytes=%d-", pos))
			if err != nil {
				return err
			}
			if first, ok := contentRangeFirst(resp.Header.Get("Content-Range")); resp.StatusCode != http.StatusPartialContent || !ok || first != pos {
				resp.Body.Close()
				return fmt.Errorf("reprise refusée par le fournisseur (statut %d)", resp.StatusCode)
			}
			body = guardStall(resp.Body)
		}
	}
	// The provider sometimes cuts a response midway (a single connection, another request arrives):
	// we resume where it stopped, so that the player does receive all the announced bytes.
	for tries := 0; ; tries++ {
		n, err := io.Copy(out, io.LimitReader(body, end-pos+1))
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
		slog.Warn("direct: provider response cut, resuming", "byte", pos, "err", err)
		RecordRelay(RelayEvent{Kind: EventVODCut})
		body.Close() // a single connection: the old one is closed before requesting the rest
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
		body = guardStall(resp.Body)
	}
}

// unsatisfiedRange is the only Content-Range a 416 may carry.
var unsatisfiedRange = regexp.MustCompile(`^bytes \*/\d+$`)

// directRetries: maximum resumes when the provider cuts a response midway.
const directRetries = 5

// resumeBackoff: wait before resume number tries (0, 1…) of a cut response: the provider frees the cut
// connection before accepting the next one.
var resumeBackoff = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}

// resumeWait waits before a resume; false if playback was abandoned in the meantime.
func resumeWait(ctx context.Context, tries int) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(resumeBackoff[min(tries, len(resumeBackoff)-1)]):
		return true
	}
}

// parseRange reads a simple range "bytes=A-B", "bytes=A-" (to = -1) or "bytes=-N" (from = -N, to = -1).
// ok is false without a header, for several ranges or an unreadable value.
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

// contentRangeFirst reads the first byte of "bytes A-B/SIZE" (SIZE may be "*").
func contentRangeFirst(cr string) (int64, bool) {
	a, _, found := strings.Cut(strings.TrimPrefix(strings.TrimSpace(cr), "bytes "), "-")
	v, err := strconv.ParseInt(strings.TrimSpace(a), 10, 64)
	return v, found && err == nil
}

// responseSpan returns the range actually sent by the provider (first and last byte) and the total size
// (0 if unknown). A 200 response covers the whole file, even when the provider adds a Content-Range to it.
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
