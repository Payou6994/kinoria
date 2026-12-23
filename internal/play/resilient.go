package play

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"
)

// Resuming a cut channel (internal relay): the provider sometimes cuts a live stream or stops
// sending without closing. Rather than ending the broadcast (all viewers see "the channel was
// interrupted"), the channel is reopened and distribution resumes. Always a single connection: the old one is
// closed before opening the new one, and the connection reservation (lease) stays the same.

const (
	// liveStall: without any data during this time, the stream is considered stuck and reopened.
	liveStall = 12 * time.Second
	// liveRetryFor: maximum duration of retries after a cut, before giving up.
	liveRetryFor = 45 * time.Second
)

// liveBackoff: waits between two reopening attempts (the last one repeats until liveRetryFor).
var liveBackoff = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}

// Resilient reads a live stream and reopens it (open) when it is cut or stuck. Close stops it for good.
type Resilient struct {
	open  func(ctx context.Context) (io.ReadCloser, error)
	label string
	stall time.Duration
	retry time.Duration

	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	body    io.ReadCloser
	stalled bool
	timer   *time.Timer

	reprises int // successful reopenings (statistics)

	// A reopening only counts as a recovery once the stream really flows again (resumeBytes): a channel that answers
	// then closes at once was otherwise reopened every 500 ms forever. Until then, the
	// waits keep growing and the give-up deadline runs from the first cut. Touched by the reading goroutine only.
	cutAt       time.Time
	attempts    int
	sinceReopen int64
}

// resumeBytes: data received after a reopening for the stream to count as flowing again.
const resumeBytes = 1 << 20

// Reprises: number of times the stream was resumed after a cut.
func (r *Resilient) Reprises() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reprises
}

// NewResilient opens the stream a first time; an error at this opening is returned as is (channel refused,
// connection busy…), only later cuts are resumed. opening: gives up this first opening when it ends (nobody waits for the
// channel any more); the stream, once open, lives until Close.
func NewResilient(opening context.Context, label string, open func(ctx context.Context) (io.ReadCloser, error)) (*Resilient, error) {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Resilient{open: open, label: label, stall: liveStall, retry: liveRetryFor, ctx: ctx, cancel: cancel}
	stop := context.AfterFunc(opening, cancel)
	body, err := open(ctx)
	if !stop() && err == nil { // given up just as it opened
		_ = body.Close()
		err = opening.Err()
	}
	if err != nil {
		cancel()
		return nil, err
	}
	r.body = body
	r.timer = time.AfterFunc(r.stall, r.onStall)
	return r, nil
}

// onStall: no data since r.stall, the connection is closed; Read sees the error and reopens.
func (r *Resilient) onStall() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.body != nil && r.ctx.Err() == nil {
		r.stalled = true
		_ = r.body.Close()
	}
}

func (r *Resilient) Read(p []byte) (int, error) {
	for {
		r.mu.Lock()
		body := r.body
		r.mu.Unlock()
		if body == nil {
			return 0, io.ErrClosedPipe
		}
		n, err := body.Read(p)
		if n > 0 {
			r.timer.Reset(r.stall)
			if !r.cutAt.IsZero() {
				r.sinceReopen += int64(n)
				if r.sinceReopen >= resumeBytes {
					r.cutAt, r.attempts = time.Time{}, 0
				}
			}
			return n, nil
		}
		if err == nil {
			continue
		}
		if r.ctx.Err() != nil {
			return 0, io.EOF // stop requested (last viewer gone)
		}
		r.mu.Lock()
		why := err
		if r.stalled {
			why = errors.New("aucune donnée depuis " + r.stall.String())
		}
		r.stalled = false
		r.mu.Unlock()
		if !r.reopen(why) {
			return 0, err
		}
	}
}

// reopen closes the cut stream then reopens it, with increasing waits, for r.retry at most.
func (r *Resilient) reopen(why error) bool {
	slog.Warn("live: stream cut, resuming", "channel", r.label, "err", why)
	r.mu.Lock()
	if r.body != nil {
		_ = r.body.Close() // a single connection: the old one is closed before reopening one
	}
	r.mu.Unlock()
	if r.cutAt.IsZero() {
		r.cutAt = time.Now()
	}
	cut := r.cutAt
	deadline := cut.Add(r.retry)
	for i := r.attempts; time.Now().Before(deadline); i++ {
		wait := liveBackoff[min(i, len(liveBackoff)-1)]
		select {
		case <-r.ctx.Done():
			return false
		case <-time.After(wait):
		}
		body, err := r.open(r.ctx)
		if err != nil {
			slog.Warn("live: resume impossible for now", "channel", r.label, "attempt", i+1, "err", err)
			continue
		}
		r.mu.Lock()
		if r.ctx.Err() != nil {
			r.mu.Unlock()
			_ = body.Close()
			return false
		}
		r.body = body
		r.reprises++
		r.mu.Unlock()
		r.attempts, r.sinceReopen = i+1, 0
		r.timer.Reset(r.stall)
		slog.Info("live: stream resumed", "channel", r.label, "attempt", i+1)
		RecordRelay(RelayEvent{Kind: EventResume, Name: r.label, Seconds: int(time.Since(cut).Round(time.Second) / time.Second)})
		return true
	}
	slog.Warn("live: giving up resuming", "channel", r.label, "after", r.retry)
	RecordRelay(RelayEvent{Kind: EventGiveUp, Name: r.label, Seconds: int(r.retry / time.Second)})
	return false
}

// Close stops playback and closes the provider connection.
func (r *Resilient) Close() error {
	r.cancel()
	r.timer.Stop()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.body == nil {
		return nil
	}
	err := r.body.Close()
	r.body = nil
	return err
}
