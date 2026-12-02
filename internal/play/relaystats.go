package play

import (
	"sync"
	"time"
)

// Relay log (ticket #123): what the relay did against the provider since the server started
// (resumes after a cut, switches to another version, give-ups), shown in the administration.

// Relay events.
const (
	EventResume   = "reprise" // channel cut or stuck, reopened
	EventFallback = "bascule" // channel replaced by another version
	EventGiveUp   = "abandon" // resume impossible, playback stopped
	EventVODCut   = "coupure" // movie response cut midway, rest requested again
)

// RelayEvent: a relay event. Name: channel (empty for a movie); Other: fallback version; Seconds:
// duration of the cut or of the wait before giving up.
type RelayEvent struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Name    string    `json:"name,omitempty"`
	Other   string    `json:"other,omitempty"`
	Seconds int       `json:"seconds,omitempty"`
}

// RelayStats: counters since startup and latest events (most recent first).
type RelayStats struct {
	Resumes   int          `json:"resumes"`
	Fallbacks int          `json:"fallbacks"`
	GiveUps   int          `json:"giveUps"`
	Events    []RelayEvent `json:"events"`
}

const relayEventsKept = 30

var relayLog struct {
	mu sync.Mutex
	s  RelayStats
}

// RecordRelay records a relay event.
func RecordRelay(e RelayEvent) {
	if e.At.IsZero() {
		e.At = time.Now()
	}
	relayLog.mu.Lock()
	defer relayLog.mu.Unlock()
	switch e.Kind {
	case EventResume, EventVODCut:
		relayLog.s.Resumes++
	case EventFallback:
		relayLog.s.Fallbacks++
	case EventGiveUp:
		relayLog.s.GiveUps++
	}
	relayLog.s.Events = append([]RelayEvent{e}, relayLog.s.Events...)
	if len(relayLog.s.Events) > relayEventsKept {
		relayLog.s.Events = relayLog.s.Events[:relayEventsKept]
	}
}

// Relay returns a copy of the relay log.
func Relay() RelayStats {
	relayLog.mu.Lock()
	defer relayLog.mu.Unlock()
	s := relayLog.s
	s.Events = append([]RelayEvent{}, s.Events...)
	return s
}
