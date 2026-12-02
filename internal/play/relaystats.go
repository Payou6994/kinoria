package play

import (
	"sync"
	"time"
)

// Journal du relais (ticket #123) : ce que le relais a fait face au fournisseur depuis le démarrage du serveur
// (reprises après coupure, bascules vers une autre version, abandons), affiché dans l'administration.

// Événements du relais.
const (
	EventResume   = "reprise" // chaîne coupée ou bloquée, rouverte
	EventFallback = "bascule" // chaîne remplacée par une autre version
	EventGiveUp   = "abandon" // reprise impossible, lecture arrêtée
	EventVODCut   = "coupure" // réponse d'un film coupée en cours, suite redemandée
)

// RelayEvent : un événement du relais. Name : chaîne (vide pour un film) ; Other : version de secours ; Seconds :
// durée de la coupure ou de l'attente avant abandon.
type RelayEvent struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Name    string    `json:"name,omitempty"`
	Other   string    `json:"other,omitempty"`
	Seconds int       `json:"seconds,omitempty"`
}

// RelayStats : compteurs depuis le démarrage et derniers événements (les plus récents d'abord).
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

// RecordRelay note un événement du relais.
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

// Relay renvoie une copie du journal du relais.
func Relay() RelayStats {
	relayLog.mu.Lock()
	defer relayLog.mu.Unlock()
	s := relayLog.s
	s.Events = append([]RelayEvent{}, s.Events...)
	return s
}
