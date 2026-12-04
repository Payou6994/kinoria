package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kinoria/internal/play"
)

// testSession registers a session whose cancellation closes done, like the real goroutine of hlsStart.
func testSession(m *hlsManager, id, key string, uid int64, cookie string) (*hlsSession, context.Context) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &hlsSession{id: id, key: key, uid: uid, cookie: cookie, cancel: cancel, done: make(chan struct{})}
	go func() {
		<-ctx.Done()
		close(s.done)
	}()
	m.mu.Lock()
	if m.sessions == nil {
		m.sessions = map[string]*hlsSession{}
	}
	m.sessions[id] = s
	m.mu.Unlock()
	return s, ctx
}

// Sign-out stops the sessions of that sign-in only, an account change all of the account's, a restore every one
// (audit of 3 December 2026, ticket #161: the HLS lifecycle had no tests).
func TestHLSStopUser(t *testing.T) {
	var m hlsManager
	_, a := testSession(&m, "a", "1|/m/1", 1, "phone")
	_, b := testSession(&m, "b", "1|/m/2", 1, "tv")
	_, c := testSession(&m, "c", "2|/m/3", 2, "x")
	m.stopUser(1, "phone")
	if a.Err() == nil || b.Err() != nil || c.Err() != nil {
		t.Fatalf("sign-out: a %v, b %v, c %v", a.Err(), b.Err(), c.Err())
	}
	m.stopUser(1, "")
	if b.Err() == nil || c.Err() != nil {
		t.Fatalf("account change: b %v, c %v", b.Err(), c.Err())
	}
	m.stopAll()
	if c.Err() == nil {
		t.Fatal("restore: c still running")
	}
}

// A seek reopens the player's stream: the previous session of the same key stops and has released its connection
// (done) before the new one opens.
func TestHLSStopKeyWaits(t *testing.T) {
	var m hlsManager
	old, _ := testSession(&m, "old", "1|/api/titles/5/stream", 1, "")
	_, other := testSession(&m, "other", "1|/api/titles/6/stream", 1, "")
	start := time.Now()
	m.stopKey("1|/api/titles/5/stream")
	select {
	case <-old.done:
	default:
		t.Fatal("stopKey returned before the old session was done")
	}
	if other.Err() != nil || time.Since(start) > 2*time.Second {
		t.Fatalf("other session %v, waited %v", other.Err(), time.Since(start))
	}
}

// Segments already played are deleted, the last hlsKeep ones stay (a short seek back plays them again).
func TestHLSPrune(t *testing.T) {
	dir := t.TempDir()
	for n := range 40 {
		if err := os.WriteFile(filepath.Join(dir, segName(n)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := &hlsSession{dir: dir}
	s.prune(30)
	for n := range 40 {
		_, err := os.Stat(filepath.Join(dir, segName(n)))
		if kept := err == nil; kept != (n >= 30-hlsKeep) {
			t.Fatalf("segment %d kept %v", n, kept)
		}
	}
}

// The playlist is rewritten in place by ffmpeg: a truncated read serves the last complete one; a movie's starts at
// its beginning (EXT-X-START), live TV's does not.
func TestHLSPlaylist(t *testing.T) {
	dir := t.TempDir()
	write := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, play.HLSMedia), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	movie := &hlsSession{dir: dir}
	write("#EXTM3U\n#EXTINF:4.0,\nseg00000.m4s\n")
	full := string(movie.playlist())
	if !strings.Contains(full, "#EXT-X-START:TIME-OFFSET=0") || !strings.Contains(full, "seg00000.m4s") {
		t.Fatalf("movie playlist: %q", full)
	}
	write("#EXTM3U\n#EXTINF:4.0,\nseg000") // being written
	if got := string(movie.playlist()); got != full {
		t.Fatalf("truncated read: %q", got)
	}
	live := &hlsSession{dir: dir, live: true}
	write("#EXTM3U\n#EXTINF:4.0,\nseg00007.m4s\n")
	if got := string(live.playlist()); strings.Contains(got, "EXT-X-START") {
		t.Fatalf("live playlist: %q", got)
	}
}
