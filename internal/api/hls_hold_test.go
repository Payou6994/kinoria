package api

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A movie converted far ahead of the player waits until the player catches up (ticket #158).
func TestHLSHold(t *testing.T) {
	dir := t.TempDir()
	s := &hlsSession{dir: dir}
	if err := os.WriteFile(filepath.Join(dir, segName(hlsAhead+5)), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if n := s.newest(); n != hlsAhead+5 {
		t.Fatalf("newest %d", n)
	}
	released := make(chan struct{})
	go func() {
		s.hold(context.Background())
		close(released)
	}()
	select {
	case <-released:
		t.Fatal("not held while far ahead")
	case <-time.After(200 * time.Millisecond):
	}
	s.played.Store(10) // the player catches up
	select {
	case <-released:
	case <-time.After(3 * time.Second):
		t.Fatal("still held after the player caught up")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.played.Store(0)
	cancel()
	s.hold(ctx) // session closed: returns at once
}
