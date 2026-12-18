package api

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"kinoria/internal/play"
	"kinoria/internal/source"
	"kinoria/internal/store"
)

// launchCheckTimeout: the most a native playback waits for the header probe of a version nobody checked yet.
const launchCheckTimeout = 3 * time.Second

// probeFunc reads a file's header (play.Player.ProbeQuality); injected in tests.
type probeFunc func(ctx context.Context, src source.Source, t source.Ref) (play.FileInfo, int64, error)

// prober returns the header probe in use.
func (s *Server) prober() probeFunc {
	if s.probeQuality != nil {
		return s.probeQuality
	}
	return s.play.ProbeQuality
}

// checkAtLaunch probes a version that was never checked and records what the file says (fileChecked). It does
// nothing when the version is already checked, never waits longer than launchCheckTimeout, and gives up silently:
// the playback goes on whatever happens here.
func (s *Server) checkAtLaunch(ctx context.Context, src source.Source, t source.Ref, checked bool) {
	if checked {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, launchCheckTimeout)
	defer cancel()
	type result struct {
		f    play.FileInfo
		size int64
		err  error
	}
	done := make(chan result, 1)
	probe := s.prober()
	go func() {
		f, size, err := probe(ctx, src, t)
		done <- result{f, size, err}
	}()
	select {
	case res := <-done:
		if res.err != nil {
			slog.Debug("launch check failed", "ref", t.ID, "err", res.err)
			return
		}
		s.fileChecked(t, res.f, res.size)
	case <-ctx.Done():
		slog.Debug("launch check timed out", "ref", t.ID)
	}
}

// launchCheck is checkAtLaunch for a native playback of title t, which only ever uses the provider's connection when
// it is free: the subscription allows one, and the player is about to open it. Learning gives way first, the
// subscription's active connections and Kinoria's limit are checked as for a playback, and a short lease is held while
// probing so that nothing else takes the connection; it is released before returning. A busy connection skips the
// probe: it is made by the background loop later.
func (s *Server) launchCheck(ctx context.Context, user string, t *store.Title, src source.Source, ref source.Ref, checked bool) {
	if checked || t == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, launchCheckTimeout)
	defer cancel()
	yielded := make(chan struct{})
	go func() { s.learning.yield(); close(yielded) }()
	select {
	case <-yielded:
	case <-ctx.Done():
		return
	}
	sid, _ := store.DecodeKey(t.SourceID)
	key := fmt.Sprintf("0:check:%s", ref.ID)
	if s.streams.running(key) {
		slog.Debug("launch check skipped, connection busy", "title", t.ID)
		return
	}
	max := 0
	if s.app != nil {
		if acc, err := s.app.AccountFor(ctx, sid, true); err == nil && acc != nil && acc.MaxConnections > 0 &&
			acc.ActiveCons-s.streams.recentlyClosed(sid) >= acc.MaxConnections {
			slog.Debug("launch check skipped, connection busy", "title", t.ID)
			return
		}
		max = s.app.StreamLimitFor(ctx, sid)
	}
	if user == "" {
		user = "Kinoria"
	}
	if !s.streams.acquire(key, max, holder{sid: sid, user: user, what: fmt.Sprintf("la vérification de la qualité de « %s »", t.Name)}) {
		slog.Debug("launch check skipped, no free connection", "title", t.ID)
		return
	}
	defer s.streams.release(key, 0)
	s.checkAtLaunch(ctx, src, ref, checked)
}

// viewerName is the name shown for a lease taken on behalf of the request's account.
func viewerName(u *store.User) string {
	if u == nil {
		return "Kinoria"
	}
	return u.Username
}

// running tells whether a playback of that key is open right now (unlike holds, not for leaseGrace after it closed).
func (l *streamLeases) running(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.m[key] > 0
}
