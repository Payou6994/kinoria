package api

import (
	"net/http/httptest"
	"testing"
)

// Two devices of one account on the same film are two playbacks (each opens its own provider connection): the first
// keeps the connection, the second is refused. The same player asking again (a seek) goes through.
func TestSecondDeviceSameTitleRefused(t *testing.T) {
	f := newProbeFixture(t, oneConnection)
	tv := httptest.NewRequest("GET", "/api/titles/1/stream?player=tv", nil)
	seek := httptest.NewRequest("GET", "/api/titles/1/stream?player=tv&start=600", nil)
	phone := httptest.NewRequest("GET", "/api/titles/1/stream?player=phone", nil)
	release, msg, _ := f.s.tryLease(tv, playbackKey(tv, "movie", 1), "le film", 1)
	if release == nil {
		t.Fatalf("first player refused: %s", msg)
	}
	defer release()
	again, msg, _ := f.s.tryLease(seek, playbackKey(seek, "movie", 1), "le film", 1)
	if again == nil {
		t.Fatalf("seek refused: %s", msg)
	}
	defer again()
	if second, _, busy := f.s.tryLease(phone, playbackKey(phone, "movie", 1), "le film", 1); second != nil || !busy {
		t.Fatal("a second device opened a second provider connection")
	}
}

// Without the page's identifier (third-party players), a player is told by its address and its application.
func TestPlayerIDFallback(t *testing.T) {
	a := httptest.NewRequest("GET", "/movie/u/p/1.mkv", nil)
	a.RemoteAddr, a.Header["User-Agent"] = "192.168.1.10:5000", []string{"Infuse"}
	b := a.Clone(a.Context())
	b.RemoteAddr = "192.168.1.10:6000" // another connection of the same player
	c := a.Clone(a.Context())
	c.RemoteAddr = "192.168.1.11:5000"
	if playerID(a) != playerID(b) || playerID(a) == playerID(c) {
		t.Fatal("players told apart wrongly")
	}
}
