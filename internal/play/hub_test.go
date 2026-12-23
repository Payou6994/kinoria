package play

import (
	"bytes"
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// upstream mimics a channel's stream: data sent on demand, until it is closed.
type upstream struct {
	pr *io.PipeReader
	pw *io.PipeWriter
}

func newUpstream() *upstream {
	pr, pw := io.Pipe()
	return &upstream{pr: pr, pw: pw}
}

func (u *upstream) Read(p []byte) (int, error) { return u.pr.Read(p) }
func (u *upstream) Close() error               { u.pw.CloseWithError(io.EOF); return u.pr.Close() }

func readN(t *testing.T, r io.Reader, n int) []byte {
	t.Helper()
	buf := make([]byte, n)
	done := make(chan error, 1)
	go func() { _, err := io.ReadFull(r, buf); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("read blocked")
	}
	return buf
}

func TestHubSharesOneConnection(t *testing.T) {
	var h Hub
	var opens, releases atomic.Int32
	up := newUpstream()
	open := func(context.Context) (io.ReadCloser, func(), error) {
		opens.Add(1)
		return up, func() { releases.Add(1) }, nil
	}
	a, err := h.Join(context.Background(), "9001", open)
	if err != nil {
		t.Fatal(err)
	}
	first := bytes.Repeat([]byte{0x47}, tsPacket*2)
	go up.pw.Write(first)
	if got := readN(t, a, len(first)); !bytes.Equal(got, first) {
		t.Fatal("first viewer: different data")
	}

	// Second viewer: same connection, it first gets what was already broadcast, then the rest.
	b, err := h.Join(context.Background(), "9001", open)
	if err != nil {
		t.Fatal(err)
	}
	if opens.Load() != 1 || h.Viewers("9001") != 2 {
		t.Fatalf("opens %d, viewers %d", opens.Load(), h.Viewers("9001"))
	}
	if got := readN(t, b, len(first)); !bytes.Equal(got, first) {
		t.Fatal("newcomer: start of the stream missing")
	}
	next := bytes.Repeat([]byte{1}, 1000)
	go up.pw.Write(next)
	var wg sync.WaitGroup
	for _, s := range []*Sub{a, b} {
		wg.Add(1)
		go func(s *Sub) {
			defer wg.Done()
			if got := readN(t, s, len(next)); !bytes.Equal(got, next) {
				t.Error("rest of the stream differs")
			}
		}(s)
	}
	wg.Wait()

	// The first one leaves: the broadcast goes on. The last one leaves: connection closed and freed.
	a.Close()
	if releases.Load() != 0 || h.Viewers("9001") != 1 {
		t.Fatalf("after the first one left: releases %d, viewers %d", releases.Load(), h.Viewers("9001"))
	}
	b.Close()
	deadline := time.Now().Add(2 * time.Second)
	for releases.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if releases.Load() != 1 || h.Viewers("9001") != 0 {
		t.Fatalf("after the last one left: releases %d, viewers %d", releases.Load(), h.Viewers("9001"))
	}

	// New viewer afterwards: new connection.
	up = newUpstream()
	c, err := h.Join(context.Background(), "9001", open)
	if err != nil || opens.Load() != 2 {
		t.Fatalf("reopening: %v, opens %d", err, opens.Load())
	}
	c.Close()
}

func TestHubBacklogKeepsWholePackets(t *testing.T) {
	var h Hub
	up := newUpstream()
	s, _ := h.Join(context.Background(), "x", func(context.Context) (io.ReadCloser, func(), error) { return up, nil, nil })
	defer s.Close()
	go func() {
		chunk := make([]byte, 100_000)
		for i := 0; i < 40; i++ {
			up.pw.Write(chunk)
		}
	}()
	readN(t, s, 4_000_000)
	h.mu.Lock()
	b := h.m["x"]
	h.mu.Unlock()
	b.mu.Lock()
	n := len(b.backlog)
	b.mu.Unlock()
	if n == 0 || n > 2*hubBacklog {
		t.Fatalf("buffer: %d bytes", n)
	}
}

// Zapping: opening the next channel waits for the previous one to be freed, without deadlock.
func TestHubZapWaitsForRelease(t *testing.T) {
	var h Hub
	freed := make(chan struct{})
	a, _ := h.Join(context.Background(), "a", func(context.Context) (io.ReadCloser, func(), error) {
		return newUpstream(), func() { close(freed) }, nil
	})
	joined := make(chan error, 1)
	go func() {
		s, err := h.Join(context.Background(), "b", func(context.Context) (io.ReadCloser, func(), error) {
			select {
			case <-freed: // the connection of "a" is given back
				return newUpstream(), nil, nil
			case <-time.After(2 * time.Second):
				return nil, nil, io.ErrUnexpectedEOF
			}
		})
		if s != nil {
			s.Close()
		}
		joined <- err
	}()
	time.Sleep(50 * time.Millisecond) // "b" waits for its connection
	a.Close()                         // the viewer leaves "a"
	select {
	case err := <-joined:
		if err != nil {
			t.Fatalf("next channel: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("deadlock when zapping")
	}
}

// Native player: the channel goes through as is (MPEG-TS), via the shared broadcast.
func TestServeLiveDirect(t *testing.T) {
	p := New()
	open := func(context.Context) (io.ReadCloser, func(), error) {
		return io.NopCloser(strings.NewReader("TS-PAQUETS")), func() {}, nil
	}
	w := httptest.NewRecorder()
	if err := p.ServeLiveDirect(w, httptest.NewRequest("GET", "/api/live/1/stream?direct=1", nil), "1", open); err != nil {
		t.Fatal(err)
	}
	if w.Header().Get("Content-Type") != "video/mp2t" || w.Body.String() != "TS-PAQUETS" {
		t.Fatalf("stream: %q %q", w.Header().Get("Content-Type"), w.Body.String())
	}
}

// A player slow to read (native player starting up) stays connected as long as the wait does not exceed
// hubMaxPending, even if the provider sends many small chunks; beyond that, it is disconnected.
func TestSlowStartViewerKept(t *testing.T) {
	b := &broadcast{hub: &Hub{m: map[string]*broadcast{}}, subs: map[*Sub]struct{}{}}
	s := b.add()
	small := make([]byte, 1316) // seven TS packets, a common size for a network read
	for range 2000 {            // 2.6 MB in 2,000 chunks: far more than the old limit of 256 chunks
		b.publish(small)
	}
	if _, ok := b.subs[s]; !ok {
		t.Fatal("viewer disconnected although it waits less than hubMaxPending")
	}
	big := make([]byte, 1<<20)
	for range hubMaxPending>>20 + 1 {
		b.publish(big)
	}
	if _, ok := b.subs[s]; ok {
		t.Fatal("viewer kept beyond hubMaxPending")
	}
}

// Two viewers opening the same channel at the same moment: one provider connection, both watch it (the
// second used to be refused).
func TestHubSimultaneousOpensShareOneConnection(t *testing.T) {
	var h Hub
	up := newUpstream()
	var opens atomic.Int32
	open := func(context.Context) (io.ReadCloser, func(), error) {
		opens.Add(1)
		time.Sleep(100 * time.Millisecond) // the provider takes a moment to answer
		return up, nil, nil
	}
	var wg sync.WaitGroup
	subs := make([]*Sub, 2)
	for i := range subs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s, err := h.Join(context.Background(), "ch", open)
			if err != nil {
				t.Error(err)
				return
			}
			subs[i] = s
		}(i)
	}
	wg.Wait()
	if opens.Load() != 1 {
		t.Fatalf("%d provider connections, expected 1", opens.Load())
	}
	go func() { _, _ = up.pw.Write([]byte("abc")) }()
	for _, s := range subs {
		if got := readN(t, s, 3); string(got) != "abc" {
			t.Fatalf("viewer got %q", got)
		}
		s.Close()
	}
}

// The kept stream starts on a TS packet even when a resumed stream was appended in the middle of one.
func TestTSSync(t *testing.T) {
	pkt := func() []byte { p := make([]byte, tsPacket); p[0] = 0x47; return p }
	var b []byte
	b = append(b, pkt()[:100]...) // half packet (cut)
	for range 4 {
		b = append(b, pkt()...)
	}
	if got := tsSync(b, 0); got != 100 {
		t.Fatalf("sync at %d, expected 100", got)
	}
}

// The only viewer of a channel dropped for being too slow (a paused browser): the broadcast ends and the provider's
// connection is given back. It used to stay open with nobody watching, and every other playback was refused.
func TestHubDroppedLastViewerFreesConnection(t *testing.T) {
	var h Hub
	up := newUpstream()
	released := make(chan struct{})
	s, err := h.Join(context.Background(), "9001", func(context.Context) (io.ReadCloser, func(), error) {
		return up, func() { close(released) }, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		big := make([]byte, 1<<20)
		for range hubMaxPending>>20 + 2 {
			if _, err := up.pw.Write(big); err != nil {
				return
			}
		}
	}()
	select {
	case <-released:
	case <-time.After(10 * time.Second):
		t.Fatal("the connection is still held after its only viewer was dropped")
	}
	_ = s.Close()
	// The channel can be opened again.
	again := newUpstream()
	s2, err := h.Join(context.Background(), "9001", func(context.Context) (io.ReadCloser, func(), error) { return again, nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	if s2.Joined() || h.Viewers("9001") != 1 {
		t.Fatal("the channel was not opened again")
	}
	_ = s2.Close()
}
