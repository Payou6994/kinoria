package play

import (
	"context"
	"io"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// slowOpen: a channel that never answers; its opening ends only when it is given up.
func slowOpen(gone chan struct{}) OpenLive {
	return func(ctx context.Context) (io.ReadCloser, func(), error) {
		<-ctx.Done()
		close(gone)
		return nil, nil, ctx.Err()
	}
}

func within(t *testing.T, c <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(3 * time.Second):
		t.Fatal(what)
	}
}

// Leaving a channel that is still opening gives it up: the next channel used to be refused until the provider answered.
func TestHubLeavingCancelsOpening(t *testing.T) {
	var h Hub
	gone := make(chan struct{})
	a, leaveA := context.WithCancel(context.Background())
	b, leaveB := context.WithCancel(context.Background())
	defer leaveB()
	errs := make(chan error, 2)
	go func() { _, err := h.Join(a, "1", slowOpen(gone)); errs <- err }()
	time.Sleep(50 * time.Millisecond)
	go func() { _, err := h.Join(b, "1", slowOpen(gone)); errs <- err }()
	time.Sleep(50 * time.Millisecond)
	leaveA()
	select {
	case <-gone:
		t.Fatal("opening given up although a second viewer waits for it")
	case <-time.After(200 * time.Millisecond):
	}
	leaveB()
	within(t, gone, "opening still in progress with nobody left")
	for range 2 {
		if err := <-errs; err == nil {
			t.Fatal("no error for a viewer who left")
		}
	}
}

// The opening of a resilient channel follows its context; once open, the channel no longer depends on it.
func TestResilientOpeningCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_, err := NewResilient(ctx, "essai", func(ctx context.Context) (io.ReadCloser, error) { <-ctx.Done(); return nil, ctx.Err() })
		if err == nil {
			t.Error("opened after being given up")
		}
		close(done)
	}()
	cancel()
	within(t, done, "opening not given up")

	ctx, cancel = context.WithCancel(context.Background())
	up := newUpstream()
	r, err := NewResilient(ctx, "essai", func(context.Context) (io.ReadCloser, error) { return up, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cancel()
	go up.pw.Write([]byte("suite"))
	if got := readN(t, r, 5); string(got) != "suite" {
		t.Fatalf("got %q", got)
	}
}

// A replayed programme is read at the viewer's pace, and each viewer has their own.
func TestReplayFollowsItsViewer(t *testing.T) {
	var read atomic.Int64
	var opens, released atomic.Int32
	open := func(context.Context) (io.ReadCloser, func(), error) {
		opens.Add(1)
		return io.NopCloser(countReader{&read}), func() { released.Add(1) }, nil
	}
	p := New()
	for range 2 {
		ctx, cancel := context.WithCancel(context.Background())
		w := &pausedWriter{ResponseRecorder: httptest.NewRecorder(), gone: ctx.Done()}
		done := make(chan struct{})
		go func() {
			_ = p.ServeReplayDirect(w, httptest.NewRequest("GET", "/x", nil).WithContext(ctx), open)
			close(done)
		}()
		time.Sleep(150 * time.Millisecond)
		if n := read.Load(); n > 2<<20 {
			t.Fatalf("%d bytes read ahead of a paused viewer", n)
		}
		cancel()
		within(t, done, "replay still served to a viewer who left")
	}
	if opens.Load() != 2 || released.Load() != 2 {
		t.Fatalf("%d opened, %d released", opens.Load(), released.Load())
	}
}

type countReader struct{ n *atomic.Int64 }

func (c countReader) Read(p []byte) (int, error) { c.n.Add(int64(len(p))); return len(p), nil }

// pausedWriter takes nothing more after the first write, until the viewer leaves.
type pausedWriter struct {
	*httptest.ResponseRecorder
	gone <-chan struct{}
	n    int
}

func (w *pausedWriter) Write(b []byte) (int, error) {
	if w.n++; w.n > 1 {
		<-w.gone
		return 0, io.ErrClosedPipe
	}
	return len(b), nil
}
