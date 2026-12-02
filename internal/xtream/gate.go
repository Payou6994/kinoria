package xtream

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// gate spaces out API calls to the same server. Xtream panels ban addresses that fire requests back to back
// ("flood limit"): a minimum delay is kept between two calls, and after a refusal (HTTP 429 or 503) we
// wait longer and longer, up to one minute, or the time requested by Retry-After.
// Stream playback does not go through it: only player_api.php calls are concerned.
type gate struct {
	mu      sync.Mutex
	delay   time.Duration // minimum delay between two calls
	next    time.Time     // no call before this instant
	backoff time.Duration // extra wait in progress after a refusal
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

// wait reserves the next call slot and waits for it to come.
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

// refused records a refusal from the server and returns the wait before retrying.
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

// ok reports a successful call: the extra wait gradually goes down.
func (g *gate) ok() {
	g.mu.Lock()
	g.backoff /= 2
	if g.backoff < time.Second {
		g.backoff = 0
	}
	g.mu.Unlock()
}
