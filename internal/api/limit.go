package api

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"kinoria/internal/store"
)

// leaseGrace: a playback that just closed its last request stays "ongoing" for itself during this time.
// A seek in the TV's native player closes its request before opening another; the provider still counts the
// old connection for a few seconds, so the account must not be checked again in between.
const leaseGrace = 15 * time.Second

// accountLag: the provider still counts a closed connection for a while (its active connections counter is
// updated with a delay). A playback Kinoria closed more recently than that is removed from this counter before
// concluding that a device outside Kinoria is using the subscription.
// Measured: a movie closed at 10:09 was still counted at 10:13 and gone at 10:16, so 5 to 7
// minutes; one minute refused live TV for minutes after a movie. Ten minutes covers it. The cost:
// a device outside Kinoria that takes the connection in those ten minutes is not detected beforehand, and the
// provider's own refusal is what the viewer sees.
const accountLag = 10 * time.Minute

// streamLeases counts ongoing playbacks to respect the subscription's number of connections.
// A playback key is "<user>:<source no.>:<what>", what being "movie:<id>", "series:<id>" (every episode of a series
// shares it); a live channel is "0:live:<channel>", shared by every viewer (liveLease). A seek or the next episode
// restarts a request for the same playback, which therefore does not count as one more connection, even if the old
// request is not closed yet.
type streamLeases struct {
	mu  sync.Mutex
	m   map[string]int    // playback key → open requests
	who map[string]holder // playback key → who watches what (message when everything is taken)
	// playback key → every viewer, in order of arrival (a live channel is shared): the account limits count each of
	// them, and who[key] follows the earliest one still there.
	viewers map[string][]holder
	recent  map[string]time.Time // playback key → closing of its last request
	closed  map[string]time.Time // playback key → closing, for playbacks that held a connection (see minServed)
	sids    map[string]int64     // playback key → source (no. 1, 2…) of the connection, for closed playbacks
}

// minServed: a playback shorter than this most likely never got a connection from the provider (refused at once);
// it is not discounted from the provider's counter, or each refused retry renewed the accountLag blind window.
const minServed = 5 * time.Second

// holder describes an ongoing playback: user and title or channel.
type holder struct {
	sid   int64 // source whose connection the playback uses (several providers)
	uid   int64
	user  string
	what  string // "le film « Inception »", "la chaîne TF1"… (user-facing French text)
	since time.Time
}

func (l *streamLeases) active() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.m)
}

// acquire reserves a playback; false if the limit of its source (h.sid) is reached (max ≤ 0: no limit). h describes
// the playback for the other viewers (kept as long as it lasts).
func (l *streamLeases) acquire(key string, max int, h holder) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.take(key, max, h)
}

// take is acquire with the lock held.
func (l *streamLeases) take(key string, max int, h holder) bool {
	if l.m == nil {
		l.m, l.who, l.sids, l.viewers = map[string]int{}, map[string]holder{}, map[string]int64{}, map[string][]holder{}
	}
	if l.m[key] == 0 && max > 0 && l.countSource(h.sid) >= max {
		return false
	}
	h.since = time.Now()
	if l.m[key] == 0 {
		l.who[key] = h
		l.sids[key] = h.sid
	}
	l.viewers[key] = append(l.viewers[key], h)
	l.m[key]++
	return true
}

// acquireAlone is acquire for a job that must not join one already running under its key (it would open a second
// connection): false then too.
func (l *streamLeases) acquireAlone(key string, max int, h holder) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.m[key] == 0 && l.take(key, max, h)
}

// countSource counts the ongoing playbacks at a source (lock held).
func (l *streamLeases) countSource(sid int64) int {
	n := 0
	for _, h := range l.who {
		if h.sid == sid {
			n++
		}
	}
	return n
}

// userCount counts the ongoing playbacks of an account, a shared live channel included (once per playback key:
// a seek's overlapping request is the same playback).
func (l *streamLeases) userCount(uid int64) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, vs := range l.viewers {
		if watching(vs, uid) {
			n++
		}
	}
	return n
}

func watching(vs []holder, uid int64) bool {
	for _, h := range vs {
		if h.uid == uid {
			return true
		}
	}
	return false
}

// userLimit checks the account's own limit of simultaneous playbacks (rights); "" if it is not reached.
func (s *Server) userLimit(r *http.Request, key string) string {
	u := currentUser(r)
	max := u.Effective().MaxStreams
	if u == nil || max <= 0 || s.streams.holdsFor(key, u.ID) || s.streams.userCount(u.ID) < max {
		return ""
	}
	if max == 1 {
		return "Votre compte est limité à une lecture à la fois : arrêtez celle en cours pour lancer celle-ci."
	}
	return fmt.Sprintf("Votre compte est limité à %d lectures simultanées : arrêtez-en une pour lancer celle-ci.", max)
}

// busyMessage explains a refusal: who uses the connections, and for what. others: connections taken outside Kinoria.
func (l *streamLeases) busyMessage(sid int64, max int, detail bool) string {
	l.mu.Lock()
	var hs []holder
	for _, h := range l.who {
		if h.sid == sid {
			hs = append(hs, h)
		}
	}
	l.mu.Unlock()
	sort.Slice(hs, func(i, j int) bool { return hs[i].since.Before(hs[j].since) })
	if len(hs) > 0 && !detail {
		// Only an administrator sees who watches what; other accounts get a general message.
		if max == 1 {
			return "La connexion de l'abonnement est déjà utilisée par une autre lecture. Réessayez quand elle se libère."
		}
		return "Toutes les connexions de l'abonnement sont utilisées. Réessayez quand l'une d'elles se libère."
	}
	if len(hs) == 0 {
		if max == 1 {
			return "La connexion de l'abonnement est déjà utilisée hors de Kinoria (TV ou autre appareil). Réessayez quand elle se libère."
		}
		return "Les connexions de l'abonnement sont toutes utilisées hors de Kinoria (TV ou autre appareil). Réessayez quand l'une d'elles se libère."
	}
	parts := make([]string, len(hs))
	for i, h := range hs {
		parts[i] = fmt.Sprintf("%s regarde %s depuis %s", h.user, h.what, sinceText(h.since))
	}
	head := "La connexion de l'abonnement est utilisée : "
	if len(hs) > 1 {
		head = "Les connexions de l'abonnement sont utilisées : "
	}
	return head + strings.Join(parts, " ; ") + ". Arrêtez une lecture pour lancer celle-ci."
}

// sinceText: readable duration ("3 min", "1 h 20").
func sinceText(t time.Time) string {
	d := time.Since(t).Round(time.Minute)
	switch {
	case d < time.Minute:
		return "moins d'une minute"
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	h, m := int(d.Hours()), int(d.Minutes())%60
	if m == 0 {
		return fmt.Sprintf("%d h", h)
	}
	return fmt.Sprintf("%d h %02d", h, m)
}

// holds tells whether a playback is already ongoing under this key (seek, next episode), or just was.
func (l *streamLeases) holds(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.m[key] > 0 || time.Since(l.recent[key]) < leaseGrace
}

// holdsFor: like holds, but an ongoing playback only counts for an account already among its viewers (another
// account joining a shared channel is checked against its own limit).
func (l *streamLeases) holdsFor(key string, uid int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m[key] > 0 {
		return watching(l.viewers[key], uid)
	}
	return time.Since(l.recent[key]) < leaseGrace
}

// release ends one request of the playback, opened by account uid.
func (l *streamLeases) release(key string, uid int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if vs := l.viewers[key]; len(vs) > 0 {
		i := len(vs) - 1
		for j, h := range vs {
			if h.uid == uid {
				i = j
				break
			}
		}
		l.viewers[key] = append(vs[:i:i], vs[i+1:]...)
	}
	if l.m[key] <= 1 {
		lasted := time.Since(l.who[key].since)
		delete(l.m, key)
		delete(l.who, key)
		delete(l.viewers, key)
		if l.recent == nil {
			l.recent, l.closed = map[string]time.Time{}, map[string]time.Time{}
		}
		for k, at := range l.recent {
			if time.Since(at) > accountLag {
				delete(l.recent, k)
				delete(l.closed, k)
				if l.m[k] == 0 {
					delete(l.sids, k)
				}
			}
		}
		l.recent[key] = time.Now()
		if lasted >= minServed {
			l.closed[key] = time.Now()
		}
	} else {
		l.m[key]--
		// The earliest viewer still there is the one named in the busy message (the first may have left).
		if vs := l.viewers[key]; len(vs) > 0 {
			first := vs[0]
			// since stays the connection's: it decides whether the closed connection is discounted (minServed).
			first.sid, first.what, first.since = l.who[key].sid, l.who[key].what, l.who[key].since
			if l.who[key].uid != first.uid {
				l.who[key] = first
			}
		}
	}
}

// tryLease reserves a playback at source sid; otherwise returns the refusal message and busy (true: the source is
// busy, another source can take over; false: limit specific to the Kinoria account).
func (s *Server) tryLease(r *http.Request, what, label string, sid int64) (release func(), msg string, busy bool) {
	u := currentUser(r)
	uid, name := int64(0), "quelqu'un"
	if u != nil {
		uid, name = u.ID, u.Username
	}
	key := fmt.Sprintf("%d:%d:%s", uid, sid, what)
	// A playback always comes before background work (credits learned ahead, quality probes): raised before the yield,
	// this makes a background job that takes the connection meanwhile give it back before opening anything.
	defer s.learning.playbackStarting()()
	s.learning.yield()
	if s.afterYield != nil {
		s.afterYield()
	}
	if msg := s.userLimit(r, key); msg != "" {
		return nil, msg, false
	}
	// A launch probe of the same player (a parallel request) holds the connection for a few seconds: wait for it.
	s.streams.waitChecks(r.Context(), sid)
	if !s.streams.holds(key) {
		// New playback with an Xtream source: the account counts every connection of the subscription, including
		// those Kinoria does not see (live TV, other devices). We check that one is left.
		if acc, err := s.app.AccountFor(r.Context(), sid, true); err == nil && acc != nil && acc.MaxConnections > 0 &&
			acc.ActiveCons-s.streams.recentlyClosed(sid) >= acc.MaxConnections {
			return nil, s.streams.busyMessage(sid, acc.MaxConnections, isAdmin(r)), true
		}
	}
	max := s.app.StreamLimitFor(r.Context(), sid)
	deadline := time.Now().Add(backgroundBackOff)
	for !s.streams.acquire(key, max, holder{sid: sid, uid: uid, user: name, what: label}) {
		// Background work that took the connection after the yield gives it back at once (playbackStarting): wait for
		// it instead of refusing the playback.
		if !s.streams.freeWithoutBackground(sid, max) || time.Now().After(deadline) || r.Context().Err() != nil {
			return nil, s.streams.busyMessage(sid, max, isAdmin(r)), true
		}
		s.learning.yield()
		time.Sleep(50 * time.Millisecond)
	}
	return func() { s.streams.release(key, uid) }, "", false
}

// backgroundBackOff: the most a playback waits for background work to give the connection back.
const backgroundBackOff = 2 * time.Second

// checkWait: the most a playback waits for a launch probe holding the connection (it gives up after
// launchCheckTimeout, and waits a second at most for ffprobe to be gone).
const checkWait = launchCheckTimeout + time.Second

// Lease keys of the work Kinoria does on its own, which a playback never loses to.
const (
	learnKeyPrefix = "0:learn:" // credits learned ahead
	probeKeyPrefix = "0:probe:" // quality probe in the background
	checkKeyPrefix = "0:check:" // quality probe at a native playback's start
)

func backgroundKey(key string) bool {
	return strings.HasPrefix(key, learnKeyPrefix) || strings.HasPrefix(key, probeKeyPrefix)
}

// freeWithoutBackground tells whether source sid would have a free connection (limit max) without the background
// leases, and holds at least one of them.
func (l *streamLeases) freeWithoutBackground(sid int64, max int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	others, bg := 0, 0
	for k, h := range l.who {
		switch {
		case h.sid != sid:
		case backgroundKey(k):
			bg++
		default:
			others++
		}
	}
	return bg > 0 && (max <= 0 || others < max)
}

// checking tells whether a launch probe holds a connection of source sid.
func (l *streamLeases) checking(sid int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, h := range l.who {
		if h.sid == sid && strings.HasPrefix(k, checkKeyPrefix) {
			return true
		}
	}
	return false
}

// waitChecks waits (checkWait at most) while a launch probe holds a connection of source sid.
func (l *streamLeases) waitChecks(ctx context.Context, sid int64) {
	deadline := time.Now().Add(checkWait)
	for l.checking(sid) && time.Now().Before(deadline) && ctx.Err() == nil {
		time.Sleep(50 * time.Millisecond)
	}
}

// unacquire takes back an acquire that opened nothing: no grace period, nothing discounted from the provider's counter.
func (l *streamLeases) unacquire(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m[key] <= 1 {
		delete(l.m, key)
		delete(l.who, key)
		delete(l.viewers, key)
		return
	}
	l.m[key]--
	if vs := l.viewers[key]; len(vs) > 0 {
		l.viewers[key] = vs[:len(vs)-1]
	}
}

// recentlyClosed counts the playbacks closed by Kinoria less than accountLag ago and not resumed since: the
// provider may still count them among the active connections.
func (l *streamLeases) recentlyClosed(sid int64) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for k, at := range l.closed {
		if l.m[k] == 0 && l.sids[k] == sid && time.Since(at) < accountLag {
			n++
		}
	}
	return n
}

// errLiveRefused: no free connection to open a channel (message for the viewer).
type errLiveRefused struct{ msg string }

func (e errLiveRefused) Error() string { return e.msg }

// liveWait: when zapping, the previous channel releases its connection a moment after the next one is requested.
const liveWait = 4 * time.Second

// liveLease reserves the connection of a channel broadcast. The key is the channel's, not the viewer's: everyone
// watching it shares the same connection (see play.Hub).
func (s *Server) liveLease(r *http.Request, channel int64, label string) (func(), error) {
	return s.channelLease(r, fmt.Sprintf("0:live:%d", channel), channel, label)
}

// channelLease reserves a provider connection under key for a stream of this channel (its broadcast, or a programme
// replayed from its archive).
func (s *Server) channelLease(r *http.Request, key string, channel int64, label string) (func(), error) {
	name, uid := "quelqu'un", int64(0)
	if u := currentUser(r); u != nil {
		name, uid = u.Username, u.ID
	}
	defer s.learning.playbackStarting()() // a playback always comes before background work (see tryLease)
	s.learning.yield()
	if msg := s.userLimit(r, key); msg != "" {
		return nil, errLiveRefused{msg}
	}
	// We check that the subscription has a connection left (TV or another device outside Kinoria), without counting
	// the playbacks Kinoria just closed (zapping, another movie): the provider still counts them for a while.
	sid, _ := store.DecodeKey(channel)
	s.streams.waitChecks(r.Context(), sid) // a launch probe holds the connection for a few seconds: wait for it
	if !s.streams.holds(key) {
		if acc, err := s.app.AccountFor(r.Context(), sid, true); err == nil && acc != nil && acc.MaxConnections > 0 &&
			acc.ActiveCons-s.streams.recentlyClosed(sid) >= acc.MaxConnections {
			return nil, errLiveRefused{s.streams.busyMessage(sid, acc.MaxConnections, isAdmin(r))}
		}
	}
	max := s.app.StreamLimitFor(r.Context(), sid)
	deadline := time.Now().Add(liveWait)
	for !s.streams.acquire(key, max, holder{sid: sid, uid: uid, user: name, what: label}) {
		if time.Now().After(deadline) || r.Context().Err() != nil {
			return nil, errLiveRefused{s.streams.busyMessage(sid, max, isAdmin(r))}
		}
		if s.streams.freeWithoutBackground(sid, max) {
			s.learning.yield()
		}
		time.Sleep(200 * time.Millisecond)
	}
	return func() { s.streams.release(key, uid) }, nil
}

// isAdmin tells whether the request comes from an administrator.
func isAdmin(r *http.Request) bool {
	u := currentUser(r)
	return u != nil && u.IsAdmin
}
