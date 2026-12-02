package play

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"
)

// Resuming a cut channel (ticket #123, internal relay): the provider sometimes cuts a live stream or stops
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
}

// Reprises: number of times the stream was resumed after a cut.
func (r *Resilient) Reprises() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reprises
}

// NewResilient opens the stream a first time; an error at this opening is returned as is (channel refused,
// connection busy…), only later cuts are resumed.
func NewResilient(label string, open func(ctx context.Context) (io.ReadCloser, error)) (*Resilient, error) {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Resilient{open: open, label: label, stall: liveStall, retry: liveRetryFor, ctx: ctx, cancel: cancel}
	body, err := open(ctx)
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
	cut := time.Now()
	deadline := cut.Add(r.retry)
	for i := 0; time.Now().Before(deadline); i++ {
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
