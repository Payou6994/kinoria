package api

import (
	"context"
	"errors"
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

// probeServed tells whether a probe that ended with err used the provider's connection: anything but a probe that
// never asked for the file (ffprobe missing, failure before the first request) counts, a cancelled one included.
func probeServed(err error) bool {
	return err == nil || !errors.Is(err, play.ErrNoFFmpeg) && !errors.Is(err, play.ErrNotOpened)
}

// checkAtLaunch probes a version that was never checked and records what the file says (fileChecked). It does
// nothing when the version is already checked, never waits longer than launchCheckTimeout, and gives up silently:
// the playback goes on whatever happens here. served: the probe used the provider's connection (or may have: one that
// timed out); failed: it ran without result (error or timeout).
func (s *Server) checkAtLaunch(ctx context.Context, src source.Source, t source.Ref, checked bool) (served, failed bool) {
	if checked {
		return false, false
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
			return probeServed(res.err), true
		}
		s.fileChecked(t, res.f, res.size)
		return true, false
	case <-ctx.Done():
		slog.Debug("launch check timed out", "ref", t.ID)
		// The caller releases its lease next: ffprobe, cancelled with ctx, must be gone before the playback opens
		// its own connection (bounded: a probe that ignores its context is not waited for).
		select {
		case res := <-done:
			return probeServed(res.err), true
		case <-time.After(time.Second):
			return true, true // unknown: counted as served, the safe side for the provider's lagging counter
		}
	}
}

// launchCheck is checkAtLaunch for the first request of a native playback (what: "movie:<id>", "series:<id>", as in
// failover), made before the playback takes its own lease. It only ever uses the provider's connection when it is
// free: the subscription allows one, and the player is about to open it. It skips when the playback is already
// running or just closed (a seek reopens its request within leaseGrace), when any lease of the source is held or
// was just given back, and when the subscription's active connections or Kinoria's limit are reached. Learning gives
// way first. A short lease (one key per source, like the background probe's) is held while probing so that nothing
// else takes the connection, and released before returning; when the probe reached the provider it counts as served
// (the provider's counter lags). A skipped probe is made later by the background loop; one that failed or timed out
// is not tried again before probeRetry (it would delay every resume by its timeout).
func (s *Server) launchCheck(ctx context.Context, u *store.User, what string, t *store.Title, src source.Source, ref source.Ref, checked bool) {
	if checked || t == nil || s.recentlyTried(ref) {
		return
	}
	// The native player's playback follows: background work must not take the connection in between.
	defer s.learning.playbackStarting()()
	ctx, cancel := context.WithTimeout(ctx, launchCheckTimeout)
	defer cancel()
	// yield can wait up to 5 s for learning to give its connection back: the 3 s budget must not wait for it, so it
	// runs on the side (a late return is harmless, it only reads the learning state).
	yielded := make(chan struct{})
	go func() { s.learning.yield(); close(yielded) }()
	select {
	case <-yielded:
	case <-ctx.Done():
		return
	}
	sid := refSource(ref)
	uid := int64(0)
	if u != nil {
		uid = u.ID
	}
	if s.streams.holds(fmt.Sprintf("%d:%d:%s", uid, sid, what)) || s.streams.sourceBusy(sid) {
		slog.Debug("launch check skipped, playback or connection busy", "title", t.ID)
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
	key := fmt.Sprintf("%s%d", checkKeyPrefix, sid)
	if !s.streams.acquireAlone(key, max, holder{sid: sid, user: viewerName(u), what: fmt.Sprintf("la vérification de la qualité de « %s »", t.Name)}) {
		slog.Debug("launch check skipped, no free connection", "title", t.ID)
		return
	}
	served, failed := s.checkAtLaunch(ctx, src, ref, checked)
	if served {
		s.streams.releaseServed(key)
	} else {
		s.streams.release(key, 0)
	}
	if failed {
		s.markTried(ref)
	}
}

// viewerName is the name shown for a lease taken on behalf of the request's account.
func viewerName(u *store.User) string {
	if u == nil {
		return "Kinoria"
	}
	return u.Username
}

// sourceBusy tells whether a playback of source sid is open, or was closed less than leaseGrace ago (its connection
// is then still the provider's).
func (l *streamLeases) sourceBusy(sid int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, h := range l.who {
		if h.sid == sid {
			return true
		}
	}
	for k, at := range l.recent {
		if l.sids[k] == sid && time.Since(at) < leaseGrace {
			return true
		}
	}
	return false
}

// releaseServed ends a lease that opened the provider's connection, however briefly: the provider's counter lags
// behind (accountLag), so it must be discounted like a playback's even below minServed, or the playback that follows
// would find the account full.
func (l *streamLeases) releaseServed(key string) {
	l.release(key, 0)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m[key] == 0 {
		l.closed[key] = time.Now()
	}
}
