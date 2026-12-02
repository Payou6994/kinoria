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

// cutReader rend ses données puis une erreur (coupure du fournisseur).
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

// Coupure : la chaîne est rouverte, les données continuent ; jamais deux connexions ouvertes à la fois.
func TestResilientReopensAfterCut(t *testing.T) {
	fastBackoff(t)
	var opens, open atomic.Int32
	parts := []string{"AAAA", "BBBB", "CCCC"}
	var last *cutReader
	r, err := NewResilient("essai", func(ctx context.Context) (io.ReadCloser, error) {
		if last != nil && !last.closed.Load() {
			t.Error("nouvelle connexion ouverte avant la fermeture de la précédente")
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
		t.Fatalf("données = %q", got)
	}
	if r.Reprises() != 2 {
		t.Fatalf("reprises = %d, attendu 2", r.Reprises())
	}
	_ = r.Close()
}

// stuckReader ne rend rien tant qu'il n'est pas fermé (fournisseur qui cesse d'envoyer sans couper).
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

// Blocage : sans données pendant stall, la connexion est fermée puis rouverte.
func TestResilientReopensWhenStalled(t *testing.T) {
	fastBackoff(t)
	var opens atomic.Int32
	r, err := NewResilient("essai", func(ctx context.Context) (io.ReadCloser, error) {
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
		t.Fatalf("lecture après blocage = %q, %v", buf[:n], err)
	}
	_ = r.Close()
}

// Close pendant une lecture : fin propre, pas de reprise.
func TestResilientCloseStops(t *testing.T) {
	var opens atomic.Int32
	r, err := NewResilient("essai", func(ctx context.Context) (io.ReadCloser, error) {
		opens.Add(1)
		return &stuckReader{done: make(chan struct{})}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(20 * time.Millisecond); _ = r.Close() }()
	if _, err := r.Read(make([]byte, 8)); err != io.EOF && err != io.ErrClosedPipe {
		t.Fatalf("après Close : %v", err)
	}
	if opens.Load() != 1 {
		t.Fatalf("%d ouvertures après Close", opens.Load())
	}
}
