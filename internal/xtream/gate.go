package xtream

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// gate espace les appels à l'API d'un même serveur. Les panneaux Xtream bannissent les adresses qui enchaînent les
// requêtes (« flood limit ») : on garde un délai minimal entre deux appels, et après un refus (HTTP 429 ou 503) on
// patiente de plus en plus longtemps, jusqu'à une minute, ou le temps demandé par Retry-After.
// La lecture des flux n'y passe pas : seuls les appels player_api.php sont concernés.
type gate struct {
	mu      sync.Mutex
	delay   time.Duration // délai minimal entre deux appels
	next    time.Time     // pas d'appel avant cet instant
	backoff time.Duration // attente supplémentaire en cours après un refus
	now     func() time.Time
	sleep   func(context.Context, time.Duration) error
}

const maxBackoff = time.Minute

func newGate(delay time.Duration) *gate {
	return &gate{delay: delay, now: time.Now, sleep: sleepCtx}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// wait réserve le prochain créneau d'appel et attend qu'il arrive.
func (g *gate) wait(ctx context.Context) error {
	g.mu.Lock()
	now := g.now()
	at := g.next
	if at.Before(now) {
		at = now
	}
	g.next = at.Add(g.delay + g.backoff)
	g.mu.Unlock()
	return g.sleep(ctx, at.Sub(now))
}

// refused enregistre un refus du serveur et renvoie le temps d'attente avant de réessayer.
func (g *gate) refused(resp *http.Response) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.backoff == 0 {
		g.backoff = time.Second
	} else {
		g.backoff = min(g.backoff*2, maxBackoff)
	}
	wait := g.backoff
	if resp != nil {
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
			wait = min(time.Duration(s)*time.Second, maxBackoff)
		}
	}
	if until := g.now().Add(wait); until.After(g.next) {
		g.next = until
	}
	return wait
}

// ok signale un appel réussi : l'attente supplémentaire redescend progressivement.
func (g *gate) ok() {
	g.mu.Lock()
	g.backoff /= 2
	if g.backoff < time.Second {
		g.backoff = 0
	}
	g.mu.Unlock()
}
