package api

import (
	"strings"
	"testing"
	"time"
)

func TestStreamLeases(t *testing.T) {
	var l streamLeases
	if !l.acquire("1:movie:10", 2, holder{user: "moi", what: "1:movie:10"}) || !l.acquire("1:movie:11", 2, holder{user: "moi", what: "1:movie:11"}) {
		t.Fatal("two playbacks allowed")
	}
	if l.acquire("2:movie:12", 2, holder{user: "moi", what: "2:movie:12"}) {
		t.Fatal("third playback refused")
	}
	if !l.acquire("1:movie:10", 2, holder{user: "moi", what: "1:movie:10"}) {
		t.Fatal("a seek in the same playback does not count as a new connection")
	}
	l.release("1:movie:10", 0)
	if l.acquire("2:movie:12", 2, holder{user: "moi", what: "2:movie:12"}) {
		t.Fatal("playback 10 still has an open request")
	}
	l.release("1:movie:10", 0)
	if !l.acquire("2:movie:12", 2, holder{user: "moi", what: "2:movie:12"}) || l.active() != 2 {
		t.Fatalf("slot released: %d playbacks", l.active())
	}
	if !l.acquire("3:x", 0, holder{user: "moi", what: "3:x"}) {
		t.Fatal("max 0: no limit")
	}
	// Last request closed: the playback stays recognized for a moment (native player seek), without taking a slot.
	l.release("3:x", 0)
	if !l.holds("3:x") || l.holds("4:y") {
		t.Fatal("grace period after the last request")
	}
}

func TestBusyMessage(t *testing.T) {
	var l streamLeases
	if msg := l.busyMessage(0, 1, true); !strings.Contains(msg, "hors de Kinoria") {
		t.Errorf("no playback in Kinoria: %s", msg)
	}
	l.acquire("1:movie:10", 2, holder{user: "jeremy", what: "le film « Inception »"})
	l.acquire("0:live:5", 2, holder{user: "salon", what: "la chaîne TF1"})
	msg := l.busyMessage(0, 2, true)
	if !strings.Contains(msg, "jeremy regarde le film « Inception » depuis moins d'une minute") || !strings.Contains(msg, "salon regarde la chaîne TF1") {
		t.Errorf("message: %s", msg)
	}
	l.release("1:movie:10", 0)
	if strings.Contains(l.busyMessage(0, 2, true), "Inception") {
		t.Error("finished playback still mentioned")
	}
}

// A playback closed just now still counts at the provider: it is removed from its counter.
func TestRecentlyClosed(t *testing.T) {
	var l streamLeases
	play := func() {
		if !l.acquire("1:film:1", 1, holder{uid: 1, user: "a", what: "le film « A »"}) {
			t.Fatal("playback refused")
		}
	}
	// Refused at once by the provider (no connection ever held): not discounted (audit of 3 December 2026).
	play()
	l.release("1:film:1", 0)
	if l.recentlyClosed(0) != 0 {
		t.Fatal("playback that lasted no time counted as a closed connection")
	}
	play()
	if l.recentlyClosed(0) != 0 {
		t.Fatal("ongoing playback counted as closed")
	}
	h := l.who["1:film:1"]
	h.since = time.Now().Add(-time.Minute)
	l.who["1:film:1"] = h
	l.release("1:film:1", 0)
	if l.recentlyClosed(0) != 1 {
		t.Fatal("playback closed just now not counted")
	}
	// The provider was seen counting a closed movie for 5 to 7 minutes (#144).
	l.closed["1:film:1"] = time.Now().Add(-7 * time.Minute)
	if l.recentlyClosed(0) != 1 {
		t.Fatal("playback closed 7 minutes ago no longer counted")
	}
	l.closed["1:film:1"] = time.Now().Add(-accountLag - time.Second)
	if l.recentlyClosed(0) != 0 {
		t.Fatal("playback closed long ago still counted")
	}
	l.closed["1:film:1"] = time.Now()
	play()
	if l.recentlyClosed(0) != 0 {
		t.Fatal("resumed playback counted as closed")
	}
}

// Login lockout: failures older than failForget no longer count (audit of 3 December 2026).
func TestLimiterForgetsOldFailures(t *testing.T) {
	l := limiter{fail: map[string]*attempts{}}
	for range 50 {
		l.failedN("user:a", 50)
	}
	if l.blocked("user:a") <= 0 {
		t.Fatal("50 failures do not lock")
	}
	l.fail["user:a"].last = time.Now().Add(-2 * failForget)
	l.fail["user:a"].until = time.Time{}
	l.failedN("user:a", 50)
	if l.fail["user:a"].n != 1 || l.blocked("user:a") > 0 {
		t.Fatalf("old failures still counted: n=%d", l.fail["user:a"].n)
	}
}

// A shared live channel counts for each viewer's own limit, and names a viewer still there (ticket #156).
func TestLiveLeaseViewers(t *testing.T) {
	var l streamLeases
	key := "0:live:5"
	l.acquire(key, 2, holder{uid: 1, user: "alice", what: "la chaîne TF1"})
	l.acquire(key, 2, holder{uid: 2, user: "bob", what: "la chaîne TF1"})
	if l.userCount(1) != 1 || l.userCount(2) != 1 || l.userCount(3) != 0 {
		t.Fatalf("counts %d %d %d", l.userCount(1), l.userCount(2), l.userCount(3))
	}
	if !l.holdsFor(key, 2) || l.holdsFor(key, 3) {
		t.Fatal("holdsFor: a viewer is exempt, another account is not")
	}
	l.release(key, 1) // alice leaves first
	if l.userCount(1) != 0 || l.who[key].user != "bob" {
		t.Fatalf("after alice left: count %d, named %q", l.userCount(1), l.who[key].user)
	}
	l.release(key, 2)
	if l.active() != 0 {
		t.Fatal("channel still held")
	}
}
