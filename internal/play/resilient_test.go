package play

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"
)

// cutReader returns its data then an error (provider cut).
type cutReader struct {
	r      io.Reader
	closed atomic.Bool
}

func (c *cutReader) Read(p []byte) (int, error) {
	if c.closed.Load() {
		return 0, errors.New("connexion fermée")
	}
	n, err := c.r.Read(p)
	if err == io.EOF {
		return n, errors.New("connexion coupée par le fournisseur")
	}
	return n, err
}

func (c *cutReader) Close() error { c.closed.Store(true); return nil }

func fastBackoff(t *testing.T) {
	saved := liveBackoff
	liveBackoff = []time.Duration{time.Millisecond}
	t.Cleanup(func() { liveBackoff = saved })
}

// Cut: the channel is reopened, data goes on; never two connections open at once.
func TestResilientReopensAfterCut(t *testing.T) {
	fastBackoff(t)
	var opens, open atomic.Int32
	parts := []string{"AAAA", "BBBB", "CCCC"}
	var last *cutReader
	r, err := NewResilient(context.Background(), "essai", func(ctx context.Context) (io.ReadCloser, error) {
		if last != nil && !last.closed.Load() {
			t.Error("new connection opened before the previous one was closed")
		}
		i := opens.Add(1) - 1
		open.Add(1)
		if int(i) >= len(parts) {
			return nil, errors.New("plus rien")
		}
		last = &cutReader{r: bytes.NewReader([]byte(parts[i]))}
		return last, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	r.retry = 50 * time.Millisecond
	got, _ := io.ReadAll(r)
	if string(got) != "AAAABBBBCCCC" {
		t.Fatalf("data = %q", got)
	}
	if r.Reprises() != 2 {
		t.Fatalf("resumes = %d, expected 2", r.Reprises())
	}
	_ = r.Close()
}

// stuckReader returns nothing until it is closed (provider that stops sending without cutting).
type stuckReader struct{ done chan struct{} }

func (s *stuckReader) Read(p []byte) (int, error) { <-s.done; return 0, errors.New("fermé") }
func (s *stuckReader) Close() error {
	select {
	case <-s.done:
	default:
		close(s.done)
	}
	return nil
}

// Stall: without data during stall, the connection is closed then reopened.
func TestResilientReopensWhenStalled(t *testing.T) {
	fastBackoff(t)
	var opens atomic.Int32
	r, err := NewResilient(context.Background(), "essai", func(ctx context.Context) (io.ReadCloser, error) {
		if opens.Add(1) == 1 {
			return &stuckReader{done: make(chan struct{})}, nil
		}
		return io.NopCloser(bytes.NewReader([]byte("repris"))), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	r.stall = 30 * time.Millisecond
	r.timer.Reset(r.stall)
	buf := make([]byte, 16)
	n, err := r.Read(buf)
	if err != nil || string(buf[:n]) != "repris" {
		t.Fatalf("read after stall = %q, %v", buf[:n], err)
	}
	_ = r.Close()
}

// Close during a read: clean end, no resume.
func TestResilientCloseStops(t *testing.T) {
	var opens atomic.Int32
	r, err := NewResilient(context.Background(), "essai", func(ctx context.Context) (io.ReadCloser, error) {
		opens.Add(1)
		return &stuckReader{done: make(chan struct{})}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(20 * time.Millisecond); _ = r.Close() }()
	if _, err := r.Read(make([]byte, 8)); err != io.EOF && err != io.ErrClosedPipe {
		t.Fatalf("after Close: %v", err)
	}
	if opens.Load() != 1 {
		t.Fatalf("%d opens after Close", opens.Load())
	}
}

// A channel that answers then closes at once is not reopened forever: the give-up deadline runs from the first cut
// until the stream really flows again.
func TestResilientGivesUpOnFlappingChannel(t *testing.T) {
	fastBackoff(t)
	var opens atomic.Int32
	r, err := NewResilient(context.Background(), "essai", func(ctx context.Context) (io.ReadCloser, error) {
		opens.Add(1)
		return &cutReader{r: bytes.NewReader([]byte("x"))}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	r.retry = 50 * time.Millisecond
	done := make(chan struct{})
	go func() {
		_, _ = io.ReadAll(r)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("still reopening after 5 s (%d opens)", opens.Load())
	}
	_ = r.Close()
}
