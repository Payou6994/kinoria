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
	l.release("1:movie:10")
	if l.acquire("2:movie:12", 2, holder{user: "moi", what: "2:movie:12"}) {
		t.Fatal("playback 10 still has an open request")
	}
	l.release("1:movie:10")
	if !l.acquire("2:movie:12", 2, holder{user: "moi", what: "2:movie:12"}) || l.active() != 2 {
		t.Fatalf("slot released: %d playbacks", l.active())
	}
	if !l.acquire("3:x", 0, holder{user: "moi", what: "3:x"}) {
		t.Fatal("max 0: no limit")
	}
	// Last request closed: the playback stays recognized for a moment (native player seek), without taking a slot.
	l.release("3:x")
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
	l.release("1:movie:10")
	if strings.Contains(l.busyMessage(0, 2, true), "Inception") {
		t.Error("finished playback still mentioned")
	}
}

// A playback closed just now still counts at the provider: it is removed from its counter.
func TestRecentlyClosed(t *testing.T) {
	var l streamLeases
	if !l.acquire("1:film:1", 1, holder{uid: 1, user: "a", what: "le film « A »"}) {
		t.Fatal("first playback refused")
	}
	if l.recentlyClosed(0) != 0 {
		t.Fatal("ongoing playback counted as closed")
	}
	l.release("1:film:1")
	if l.recentlyClosed(0) != 1 {
		t.Fatal("playback closed just now not counted")
	}
	// The provider was seen counting a closed movie for 5 to 7 minutes (#144).
	l.recent["1:film:1"] = time.Now().Add(-7 * time.Minute)
	if l.recentlyClosed(0) != 1 {
		t.Fatal("playback closed 7 minutes ago no longer counted")
	}
	l.recent["1:film:1"] = time.Now().Add(-accountLag - time.Second)
	if l.recentlyClosed(0) != 0 {
		t.Fatal("playback closed long ago still counted")
	}
	l.recent["1:film:1"] = time.Now()
	l.acquire("1:film:1", 1, holder{uid: 1, user: "a", what: "le film « A »"})
	if l.recentlyClosed(0) != 0 {
		t.Fatal("resumed playback counted as closed")
	}
}
