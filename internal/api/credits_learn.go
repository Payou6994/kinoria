package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"runtime/debug"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"kinoria/internal/play"
	"kinoria/internal/source"
	"kinoria/internal/store"
)

// Opening and end credits learned ahead (ticket #268): so that the skip buttons are there from a series' first
// episode, Kinoria learns them in the background, on the provider connection only when it is free, and gives way at
// once to any playback (learning.yield, called by every lease).
//
// For a season, two episodes are learned together: the stretch their starts share is the opening credits, the one
// their ends share the end credits. When the files' chapters line up with the opening credits heard, the chapters
// follow the season's structure: the opening credits end on a chapter and the end credits are the last short one
// (nothing to listen to at the end, which the provider serves slowly). What was learned (the opening credits' music,
// the end credits' music, the chapter) is kept for the season, and every other episode is then learned alone: its
// chapters, or its start and end listened to and matched. The start of the end credits is finally moved back to where
// the picture turned to text on black: some series put their own credits, with a music of their own, before a part
// shared by every episode (studio logos, dubbing credits).
//
// The windows grow in steps and each step only downloads what is new: most opening credits are in the first three
// minutes, most end credits in the last two.

const (
	learnRecent  = 30               // latest series additions considered, after those being watched and in a list
	learnBatch   = 60               // series looked at per pass
	learnIdle    = 10 * time.Minute // wait when there is nothing to learn or the connection is busy
	learnRecheck = 6 * time.Hour    // a series with nothing left to learn is looked at again after this
	learnRetry   = 24 * time.Hour   // an episode the provider refused, or cut, is tried again after this
)

// learning: the learning in progress, if any, so that a playback can stop it; and the day's data budget.
type learning struct {
	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
	current string    // series being learned (dashboard)
	what    string    // what the job in progress does, user-facing French text (dashboard)
	since   time.Time // since when
	day     string
	used    int64
	checked map[int64]time.Time // series with nothing left to learn, and when
	// failed: episodes (UUID) that could not be read, and when: nothing is known of them, they are left out for a while.
	failed map[string]time.Time
	// probeTried: versions whose header probe was tried, and when (a failed one is tried again after probeRetry; one that
	// succeeded is not repeated even if its sheet could not be kept).
	probeTried map[string]time.Time
	// probeSettled: titles found with nothing left to probe, and when (looked at again after learnRecheck).
	probeSettled map[int64]time.Time
	// starting: playbacks between their yield and their lease; background work does not take the connection then.
	starting int
	queue    []int64       // series to learn first ("learn now" in the administration)
	wake     chan struct{} // wakes the loop up (a series queued, settings changed)
}

// yield stops a learning in progress and waits (a few seconds at most) until it has given back its connection.
func (l *learning) yield() {
	l.mu.Lock()
	cancel, done := l.cancel, l.done
	l.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
}

// playbackStarting marks a playback starting until the returned function is called. It is raised before the
// playback's yield: background work that takes the connection meanwhile (between the yield and the playback's acquire,
// an account check away) gives it back before opening anything (withBackgroundLease).
func (l *learning) playbackStarting() func() {
	l.mu.Lock()
	l.starting++
	l.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			l.starting--
			l.mu.Unlock()
		})
	}
}

// playbackPending tells whether a playback is starting.
func (l *learning) playbackPending() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.starting > 0
}

// spend adds downloaded bytes to the day's budget and tells whether some is left (budget: bytes a day, 0: none).
func (l *learning) spend(n, budget int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if d := time.Now().Format(time.DateOnly); d != l.day {
		l.day, l.used = d, 0
	}
	l.used += n
	return budget <= 0 || l.used < budget
}

// usedToday returns the bytes downloaded today.
func (l *learning) usedToday() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.day != time.Now().Format(time.DateOnly) {
		return 0
	}
	return l.used
}

// nudge wakes the loop up if it waits.
func (l *learning) nudge() {
	l.mu.Lock()
	if l.wake == nil {
		l.wake = make(chan struct{}, 1)
	}
	w := l.wake
	l.mu.Unlock()
	select {
	case w <- struct{}{}:
	default:
	}
}

func (l *learning) wakeup() chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.wake == nil {
		l.wake = make(chan struct{}, 1)
	}
	return l.wake
}

// enqueue puts a series first ("learn now") and forgets that it had nothing left to learn.
func (l *learning) enqueue(id int64) {
	l.mu.Lock()
	l.queue = append([]int64{id}, slices.DeleteFunc(l.queue, func(v int64) bool { return v == id })...)
	delete(l.checked, id)
	clear(l.failed)
	l.mu.Unlock()
	l.nudge()
}

// fail leaves an episode that could not be read out of the learning for learnRetry.
func (l *learning) fail(uuid string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failed == nil {
		l.failed = map[string]time.Time{}
	}
	l.failed[uuid] = time.Now()
}

// readable returns eps without the episodes that recently failed; without: the seasons these belong to.
func (l *learning) readable(eps []source.Episode) (out []source.Episode, without map[int]bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	maps.DeleteFunc(l.failed, func(_ string, at time.Time) bool { return time.Since(at) >= learnRetry })
	without = map[int]bool{}
	for _, e := range eps {
		if _, failed := l.failed[e.UUID]; failed {
			without[e.Season] = true
			continue
		}
		out = append(out, e)
	}
	return out, without
}

// forget removes a series from what the loop remembers.
func (l *learning) forget(id int64) {
	l.mu.Lock()
	l.queue = slices.DeleteFunc(l.queue, func(v int64) bool { return v == id })
	delete(l.checked, id)
	l.mu.Unlock()
}

// creditsSettings are the administrator's bounds on the learning.
type creditsSettings struct {
	Enabled  bool `json:"enabled"`
	From     int  `json:"from"`     // hours it may run: from From to To (0 to 24: always)
	To       int  `json:"to"`       //
	BudgetGB int  `json:"budgetGB"` // gigabytes a day, 0: no limit
}

const (
	kCreditsEnabled = "credits_learning"
	kCreditsHours   = "credits_hours"
	kCreditsBudget  = "credits_budget_gb"
)

var defaultCreditsSettings = creditsSettings{Enabled: true, From: 0, To: 24, BudgetGB: 10}

func (s *Server) creditsSettings(ctx context.Context) creditsSettings {
	c := defaultCreditsSettings
	kv, err := s.st.Settings(ctx)
	if err != nil {
		return c
	}
	if v, ok := kv[kCreditsEnabled]; ok {
		c.Enabled = v != "0"
	}
	if v, ok := kv[kCreditsHours]; ok {
		var from, to int
		if n, _ := fmt.Sscanf(v, "%d-%d", &from, &to); n == 2 && from >= 0 && from <= 24 && to >= 0 && to <= 24 {
			c.From, c.To = from, to
		}
	}
	if v, ok := kv[kCreditsBudget]; ok {
		var gb int
		if n, _ := fmt.Sscanf(v, "%d", &gb); n == 1 && gb >= 0 {
			c.BudgetGB = gb
		}
	}
	return c
}

func (c creditsSettings) budget() int64 { return int64(c.BudgetGB) << 30 }

// allows tells whether the learning may run at this hour: from From (included) to To (excluded), across midnight
// when To is before From; always when they are equal or span the whole day.
func (c creditsSettings) allows(at time.Time) bool {
	if !c.Enabled {
		return false
	}
	if c.From == c.To || (c.From == 0 && c.To == 24) {
		return true
	}
	h := at.Hour()
	if c.From < c.To {
		return h >= c.From && h < c.To
	}
	return h >= c.From || h < c.To
}

// learnLoop learns credits ahead as long as the server runs.
func (s *Server) learnLoop(ctx context.Context) {
	defer func() {
		if v := recover(); v != nil {
			slog.Error("credits learning stopped by a panic", "panic", v, "stack", string(debug.Stack()))
		}
	}()
	wait := 2 * time.Minute // the server starts first
	probedLast := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		case <-s.learning.wakeup():
		}
		wait = learnIdle
		if s.backgroundRound(ctx, &probedLast) {
			wait = 5 * time.Second
		}
	}
}

// backgroundRound does one round of background work, in the loop's goroutine so that the two jobs never use the
// provider connection at once: a version's header probe (qualitylearn.go), or a learning step. A round that probed
// gives the learning its turn in the next one (probedLast), so that a long sweep of versions never starves it; when
// the learning has nothing to do, the round probes the next version at once. A
// round whose probe was interrupted by a playback, or found the connection busy, does nothing else: the loop waits,
// the playback is about to open its connection. It answers whether something was done (the next round follows soon).
func (s *Server) backgroundRound(ctx context.Context, probedLast *bool) bool {
	learn := s.learnFn
	if learn == nil {
		learn = s.learnNext
	}
	learnt := false // the learning already had its turn in this round and found nothing
	if *probedLast {
		*probedLast = false
		if learn(ctx) {
			return true
		}
		learnt = true // nothing to learn (the usual case): go on to the next version at once
	}
	res := s.probeStep(ctx)
	*probedLast = res == probeDone
	switch res {
	case probeDone:
		return true
	case probeStopped:
		return false
	}
	return !learnt && learn(ctx)
}

// learnNext learns one step (a season's first two episodes, or one more episode) of the first series that needs it.
// It answers whether something was learned (the next step follows soon).
func (s *Server) learnNext(ctx context.Context) bool {
	src := s.app.Source()
	set := s.creditsSettings(ctx)
	if src == nil || !set.allows(time.Now()) || !s.learning.spend(0, set.budget()) {
		return false
	}
	cands, err := s.st.CreditsCandidates(ctx, learnRecent, learnBatch)
	if err != nil {
		return false
	}
	s.learning.mu.Lock()
	queued := slices.Clone(s.learning.queue)
	s.learning.mu.Unlock()
	first := make([]store.CreditsCandidate, 0, len(queued)+len(cands))
	for _, id := range queued {
		first = append(first, store.CreditsCandidate{TitleID: id})
	}
	for _, c := range cands {
		if !slices.Contains(queued, c.TitleID) {
			first = append(first, c)
		}
	}
	for _, c := range first {
		if ctx.Err() != nil {
			return false
		}
		s.learning.mu.Lock()
		at, seen := s.learning.checked[c.TitleID]
		s.learning.mu.Unlock()
		if seen && time.Since(at) < learnRecheck {
			continue
		}
		t, err := s.st.Get(ctx, c.TitleID)
		if err != nil || t == nil || t.Kind != "series" {
			continue
		}
		eps, err := s.loadEpisodes(ctx, t, src)
		if err != nil {
			continue
		}
		learned, err := s.st.LearnedEpisodes(ctx, t.ID)
		if err != nil {
			continue
		}
		eps, without := s.learning.readable(eps)
		season := seasonToLearn(eps, c.Episode, learned)
		if len(season) == 1 && without[season[0].Season] {
			// Alone only because the others could not be read: it is not given up on (learnStep), unless the season is known.
			if ref, err := s.st.CreditsSeason(ctx, t.ID, season[0].Season); err != nil || ref == nil {
				season = nil
			}
		}
		if season == nil {
			s.learning.mu.Lock()
			s.learning.queue = slices.DeleteFunc(s.learning.queue, func(v int64) bool { return v == t.ID })
			if s.learning.checked == nil {
				s.learning.checked = map[int64]time.Time{}
			}
			s.learning.checked[t.ID] = time.Now()
			s.learning.mu.Unlock()
			continue
		}
		done, busy := s.learnStep(ctx, src, t, season, learned)
		if busy {
			return false // the connection is taken: wait
		}
		if done {
			return true
		}
	}
	return false
}

// seasonToLearn returns the episodes (in order) of the season to learn for a series, or nil when nothing is left:
// the season of the episode a profile is at, then the next one; otherwise the first season.
func seasonToLearn(eps []source.Episode, at int64, learned map[string]bool) []source.Episode {
	seasons := map[int][]source.Episode{}
	var numbers []int
	for _, e := range eps {
		if _, ok := seasons[e.Season]; !ok {
			numbers = append(numbers, e.Season)
		}
		seasons[e.Season] = append(seasons[e.Season], e)
	}
	sort.Ints(numbers)
	var order []int
	for _, e := range eps {
		if at > 0 && e.ID == at {
			order = append(order, e.Season, e.Season+1)
		}
	}
	if len(order) == 0 {
		for _, n := range numbers {
			if n > 0 || len(numbers) == 1 { // season 0: specials, unless there is nothing else
				order = append(order, n)
				break
			}
		}
	}
	for _, n := range order {
		se := seasons[n]
		sort.SliceStable(se, func(i, j int) bool { return se[i].Number < se[j].Number })
		for _, e := range se {
			if !learned[e.UUID] {
				return se
			}
		}
	}
	return nil
}

// learnStep learns the season's first two episodes when the season was never learned, otherwise its next episode not
// learned yet. done: something was learned; busy: the provider connection was not free, or a file could not be read
// (nothing is recorded then: the loop waits, and the episode is left out for a while).
func (s *Server) learnStep(ctx context.Context, src source.Source, t *store.Title, season []source.Episode,
	learned map[string]bool) (done, busy bool) {
	n := season[0].Season
	ref, err := s.st.CreditsSeason(ctx, t.ID, n)
	if err != nil {
		return false, false
	}
	if ref == nil && len(season) < 2 {
		_ = s.st.MarkEpisodeLearned(ctx, season[0].UUID, t.ID, n, -1, -1) // nothing to compare it with
		return true, false
	}
	err = s.withLearnLease(ctx, src, t, func(j *learnJob) error {
		if ref == nil {
			learnt, m := j.learnSeason(t.ID, &season[0], &season[1])
			if err := j.err(); err != nil {
				return err
			}
			if err := s.st.SaveCreditsSeason(ctx, learnt); err != nil {
				return err
			}
			for i := range 2 {
				s.saveLearned(ctx, t, &season[i], m[i])
			}
			slog.Info("credits: season learned", "series", t.Name, "season", n, "chaptered", learnt.Chaptered,
				"intro", m[0].IntroStart >= 0, "credits", m[0].CreditsStart >= 0, "mb", j.bytes.Load()>>20)
			return nil
		}
		for i := range season {
			e := &season[i]
			if learned[e.UUID] {
				continue
			}
			m := j.learnEpisode(*ref, e)
			if err := j.err(); err != nil {
				return err
			}
			s.saveLearned(ctx, t, e, m)
			return nil
		}
		return nil
	})
	var unread *unreadError
	switch {
	case errors.Is(err, errLearnBusy):
		return false, true
	case errors.As(err, &unread):
		slog.Warn("credits: episode not read, tried again later", "series", t.Name, "episode", unread.uuid, "err", unread.err)
		s.learning.fail(unread.uuid)
		return false, true
	case err != nil:
		return false, false
	}
	return true, false
}

// unreadError: an episode the provider refused, or cut short, during a learning step.
type unreadError struct {
	uuid string
	err  error
}

func (e *unreadError) Error() string { return "episode " + e.uuid + ": " + e.err.Error() }
func (e *unreadError) Unwrap() error { return e.err }

// saveLearned records an episode's learned markers, and that it was learned (found or not).
// The gap found between what was learned and how the season is watched (ticket #273) is applied.
func (s *Server) saveLearned(ctx context.Context, t *store.Title, e *source.Episode, m store.Markers) {
	learnedIntro, learnedCredits := m.IntroEnd, m.CreditsStart
	if m.IntroStart >= 0 || m.CreditsStart >= 0 {
		m = withOffsets(m, s.st.SeasonOffsetsOf(ctx, t.ID, e.Season))
		m.Source = store.MarkersLearned
		if err := s.st.SetEpisodeMarkers(ctx, e.UUID, m); err != nil {
			slog.Warn("credits: markers not saved", "err", err)
			return
		}
	}
	_ = s.st.MarkEpisodeLearned(ctx, e.UUID, t.ID, e.Season, learnedIntro, learnedCredits)
}

var errLearnBusy = errors.New("provider connection busy")

// withLearnLease runs fn on the series' provider connection, only if it is free (the subscription's active
// connections and Kinoria's limit, as for a playback), as the learning in progress that any playback stops.
func (s *Server) withLearnLease(ctx context.Context, src source.Source, t *store.Title, fn func(*learnJob) error) error {
	sid, _ := store.DecodeKey(t.SourceID)
	return s.withBackgroundLease(ctx, src, sid, fmt.Sprintf("%s%d", learnKeyPrefix, t.ID), t.Name,
		fmt.Sprintf("l'apprentissage du générique de « %s »", t.Name), fn)
}

// withBackgroundLease is withLearnLease for any background job: key names the lease, name is the title the job is
// about (empty: not a learning, so not shown as one in the administration) and what its user-facing description (dashboard), sid the source whose connection fn uses. A job that
// reached the provider sets j.served: its lease is then released as a served connection (releaseServed).
func (s *Server) withBackgroundLease(ctx context.Context, src source.Source, sid int64, key, name, what string,
	fn func(*learnJob) error) error {
	if s.learning.playbackPending() {
		return errLearnBusy
	}
	if acc, err := s.app.AccountFor(ctx, sid, true); err == nil && acc != nil && acc.MaxConnections > 0 &&
		acc.ActiveCons-s.streams.recentlyClosed(sid) >= acc.MaxConnections {
		return errLearnBusy
	}
	if !s.streams.acquire(key, s.app.StreamLimitFor(ctx, sid), holder{sid: sid, user: "Kinoria", what: what}) {
		return errLearnBusy
	}
	var ear listener = s.play
	if s.ear != nil {
		ear = s.ear
	}
	j := &learnJob{play: ear, blacks: map[string][]play.Span{}, dur: map[string]float64{}}
	jctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.learning.mu.Lock()
	// Checked under the same lock a playback's yield reads cancel under: either the playback started before (it is
	// pending: give the connection back, nothing was opened), or its yield will see this job and stop it.
	if s.learning.starting > 0 {
		s.learning.mu.Unlock()
		cancel()
		s.streams.unacquire(key)
		return errLearnBusy
	}
	s.learning.cancel, s.learning.done = cancel, done
	s.learning.current, s.learning.what, s.learning.since = name, what, time.Now()
	s.learning.mu.Unlock()
	defer func() {
		cancel()
		// The lease goes before done is closed: yield returns once the connection is really free.
		if j.served || j.opened.Load() {
			s.streams.releaseServed(key)
		} else {
			s.streams.release(key, 0)
		}
		s.learning.mu.Lock()
		s.learning.cancel, s.learning.done, s.learning.current, s.learning.what = nil, nil, "", ""
		s.learning.mu.Unlock()
		close(done)
	}()
	j.ctx = jctx
	j.src = countingSource{Source: src, n: &j.bytes, opened: &j.opened}
	err := fn(j)
	s.learning.spend(j.bytes.Load(), 0)
	return err
}

// listener reads parts of an episode at the provider (play.Player).
type listener interface {
	ListenPart(ctx context.Context, src source.Source, t source.Ref, start, seconds float64, pictures bool) (play.Fingerprints, []play.Span, error)
	ProbeFile(ctx context.Context, src source.Source, t source.Ref) (string, error)
}

// learnJob is one learning step on the provider connection.
type learnJob struct {
	ctx    context.Context
	play   listener
	src    source.Source
	bytes  atomic.Int64
	blacks map[string][]play.Span // per episode: stretches of black picture seen in its end
	opened atomic.Bool            // the provider answered a stream request
	served bool                   // the job reached the provider: its connection counts as served when released
	dur    map[string]float64     // per episode: duration, once known (chapters)
	unread *unreadError           // first file that could not be read: what the step found is worth nothing
}

// err tells why what the step found must not be recorded: it was stopped, or a file could not be read.
func (j *learnJob) err() error {
	if err := j.ctx.Err(); err != nil {
		return err
	}
	if j.unread != nil {
		return j.unread
	}
	return nil
}

func (j *learnJob) fail(e *source.Episode, err error) {
	if j.unread == nil && j.ctx.Err() == nil {
		j.unread = &unreadError{uuid: e.UUID, err: err}
	}
}

// errCutShort: the provider ended a part of a file before its end.
var errCutShort = errors.New("cut short by the provider")

func episodeRef(e *source.Episode) source.Ref {
	return source.Ref{Kind: "episode", ID: e.UUID, Container: e.Container}
}

// piece listens to secs of e from from; at the end of an episode it also watches for black pictures. It listens one
// second more than it keeps, so that the fingerprints of two pieces join exactly.
func (j *learnJob) piece(e *source.Episode, from, secs float64, end bool) play.Fingerprints {
	var fp play.Fingerprints
	if j.err() != nil {
		return fp
	}
	fp, blacks, err := j.play.ListenPart(j.ctx, j.src, episodeRef(e), from, secs+1, end)
	if err != nil {
		j.fail(e, err)
		return play.Fingerprints{}
	}
	n := int(secs / play.FingerprintHop)
	// A part that ends early would shift everything joined after it. The one that reaches the end of the episode may:
	// the announced duration is rarely exact.
	if d := j.dur[e.UUID]; d > 0 && from+secs < d-10 && float64(n-len(fp[0]))*play.FingerprintHop > 1 {
		j.fail(e, errCutShort)
		return play.Fingerprints{}
	}
	j.blacks[e.UUID] = append(j.blacks[e.UUID], blacks...)
	for k := range fp {
		if len(fp[k]) > n {
			fp[k] = fp[k][:n]
		}
	}
	return fp
}

// joined returns a followed by b, phase by phase.
func joined(a, b play.Fingerprints) play.Fingerprints {
	var out play.Fingerprints
	for k := range out {
		out[k] = append(append([]uint32(nil), a[k]...), b[k]...)
	}
	return out
}

// chapters returns e's chapters and its duration (the provider's, or the file's when the provider gives none).
func (j *learnJob) chapters(e *source.Episode) ([]play.Chapter, float64) {
	out, err := j.play.ProbeFile(j.ctx, j.src, episodeRef(e))
	if err != nil {
		j.fail(e, err)
		return nil, float64(e.Duration)
	}
	d := float64(e.Duration)
	if d <= 0 {
		d = play.ProbeDuration(out)
	}
	j.dur[e.UUID] = d
	return play.ParseProbe(out), d
}

// headSteps and tailSteps: how far the windows grow, in seconds (multiples of 8 s: a whole number of fingerprint
// values).
var (
	headSteps = []float64{176, 416}
	tailSteps = []float64{120, 240, 416}
)

// learnSeason learns a season's credits from two of its episodes: what to look for in the others, and the markers
// of these two.
// The chapters the file names (« Intro », « Générique », « Credits »…) are taken as they are: only what they do not
// give is listened to.
func (j *learnJob) learnSeason(titleID int64, e0, e1 *source.Episode) (store.CreditsSeason, [2]store.Markers) {
	eps := [2]*source.Episode{e0, e1}
	var chs [2][]play.Chapter
	var dur [2]float64
	var named [2]store.Markers
	for i, e := range eps {
		chs[i], dur[i] = j.chapters(e)
		named[i], _ = chapterMarkers(chs[i], dur[i])
	}
	learnt, m := j.learnSeasonByEar(titleID, eps, chs, dur,
		named[0].IntroStart >= 0 && named[1].IntroStart >= 0, named[0].CreditsStart >= 0 && named[1].CreditsStart >= 0)
	for i := range m {
		m[i] = withNamed(m[i], named[i])
	}
	return learnt, m
}

// withNamed returns m with what the file's named chapters give in place of what was heard.
func withNamed(m, named store.Markers) store.Markers {
	if named.IntroStart >= 0 {
		m.IntroStart, m.IntroEnd = named.IntroStart, named.IntroEnd
	}
	if named.CreditsStart >= 0 {
		m.CreditsStart = named.CreditsStart
	}
	return m
}

// learnSeasonByEar learns by listening (head, end: unless the named chapters already give them in both episodes).
func (j *learnJob) learnSeasonByEar(titleID int64, eps [2]*source.Episode, chs [2][]play.Chapter, dur [2]float64,
	skipHead, skipTail bool) (store.CreditsSeason, [2]store.Markers) {
	learnt := store.CreditsSeason{TitleID: titleID, Season: eps[0].Season, IntroChapter: -1}
	m := [2]store.Markers{store.NoMarkers, store.NoMarkers}
	e0, e1 := eps[0], eps[1]

	var a, b play.Fingerprints
	heard := 0.0
	var intro *play.Match
	for _, upto := range headSteps {
		if skipHead {
			break
		}
		a = joined(a, j.piece(e0, heard, upto-heard, false))
		b = joined(b, j.piece(e1, heard, upto-heard, false))
		heard = upto
		if j.err() != nil {
			return learnt, m
		}
		if mm, ok := play.CommonPhases(a[0], b, introMin); ok && mm.Length <= introMax {
			intro = &mm
			break
		}
	}
	if intro != nil {
		learnt.Intro = slice(a[0], intro.StartA, intro.Length)
		learnt.IntroLen = intro.Length
		m[0].IntroStart, m[0].IntroEnd = intro.StartA, intro.StartA+intro.Length
		m[1].IntroStart, m[1].IntroEnd = intro.StartB, intro.StartB+intro.Length
		k0, k1 := chapterAt(chs[0], m[0].IntroEnd), chapterAt(chs[1], m[1].IntroEnd)
		if k0 > 0 && k1 > 0 {
			// The chapters follow the season's structure; their boundary is exact, the ear within a step or two.
			learnt.Chaptered = true
			m[0].IntroEnd, m[1].IntroEnd = chs[0][k0].Start, chs[1][k1].Start
			if k0 == k1 {
				learnt.IntroChapter = k0
			}
			c0, ok0 := creditsChapterOf(chs[0], dur[0])
			c1, ok1 := creditsChapterOf(chs[1], dur[1])
			if ok0 && ok1 {
				m[0].CreditsStart, m[1].CreditsStart = c0, c1
				return learnt, m
			}
		}
	}

	a, b, heard = play.Fingerprints{}, play.Fingerprints{}, 0
	var from, at [2]float64
	var found *play.Match
	for _, upto := range tailSteps {
		if skipTail || dur[0] <= upto+60 || dur[1] <= upto+60 {
			break
		}
		from[0], from[1] = dur[0]-upto, dur[1]-upto
		a = joined(j.piece(e0, from[0], upto-heard, true), a)
		b = joined(j.piece(e1, from[1], upto-heard, true), b)
		heard = upto
		if j.err() != nil {
			return learnt, m
		}
		mm, ok := play.CommonPhases(a[0], b, creditsMin)
		if !ok || mm.Length > creditsMax {
			continue
		}
		found, at = &mm, from
		learnt.Credits = slice(a[0], mm.StartA, float64(len(a[0]))*play.FingerprintHop-mm.StartA)
		// The shared music starts where both listenings start: the credits start earlier still, listen further.
		if mm.StartA > 3 || mm.StartB > 3 {
			break
		}
	}
	if found != nil {
		m[0].CreditsStart = j.refine(eps[0], dur[0], at[0]+found.StartA, at[0])
		m[1].CreditsStart = j.refine(eps[1], dur[1], at[1]+found.StartB, at[1])
		return learnt, m
	}
	// No music shared by the two ends (it changes from one episode to the next): the end credits are read from the
	// picture alone, pages of credits up to the end of the file, when both episodes have them.
	if !skipTail && heard > 0 {
		c0, ok0 := j.endPages(eps[0], dur[0], dur[0]-heard)
		c1, ok1 := j.endPages(eps[1], dur[1], dur[1]-heard)
		if ok0 && ok1 {
			m[0].CreditsStart, m[1].CreditsStart = c0, c1
			learnt.Pictures = true
		}
	}
	return learnt, m
}

// endPages returns the start of e's end credits from the picture alone (creditsEndPages), listening further back
// (two minutes at a time, up to seven minutes from the end) while they start at the start of what was listened to.
func (j *learnJob) endPages(e *source.Episode, dur, heardFrom float64) (float64, bool) {
	for {
		start, ok, further := creditsEndPages(j.blacks[e.UUID], dur, heardFrom)
		if !further || heardFrom-120 < dur-tailSteps[len(tailSteps)-1] || j.err() != nil {
			return start, ok
		}
		j.piece(e, heardFrom-120, 120, true)
		heardFrom -= 120
	}
}

// learnEpisode looks for what was learned of its season in an episode.
func (j *learnJob) learnEpisode(season store.CreditsSeason, e *source.Episode) store.Markers {
	m := store.NoMarkers
	chs, dur := j.chapters(e)
	named, _ := chapterMarkers(chs, dur)
	m = withNamed(m, named)
	if season.Chaptered && m.IntroStart < 0 {
		if k := season.IntroChapter; k > 0 && k < len(chs) && chs[k].Start < play.HeadSeconds {
			m.IntroEnd = chs[k].Start
			m.IntroStart = max(0, m.IntroEnd-season.IntroLen)
		}
	}
	if season.Chaptered && m.CreditsStart < 0 {
		if c, ok := creditsChapterOf(chs, dur); ok {
			m.CreditsStart = c
		}
	}
	if m.IntroStart < 0 && len(season.Intro) > 0 {
		var head play.Fingerprints
		heard := 0.0
		for _, upto := range headSteps {
			head = joined(head, j.piece(e, heard, upto-heard, false))
			heard = upto
			if mm, ok := play.CommonPhases(season.Intro, head, introMin); ok {
				if start := mm.StartB - mm.StartA; start >= 0 {
					m.IntroStart, m.IntroEnd = start, start+season.IntroLen
				}
				break
			}
		}
	}
	if m.CreditsStart < 0 && season.Pictures && dur > tailSteps[0]+60 {
		from := dur - tailSteps[0]
		j.piece(e, from, tailSteps[0], true)
		if c, ok := j.endPages(e, dur, from); ok {
			m.CreditsStart = c
		}
	}
	if m.CreditsStart < 0 && len(season.Credits) > 0 && dur > 0 {
		var tail play.Fingerprints
		heard := 0.0
		for _, upto := range tailSteps[:2] {
			if dur <= upto+60 || j.err() != nil {
				break
			}
			from := dur - upto
			tail = joined(j.piece(e, from, upto-heard, true), tail)
			heard = upto
			if mm, ok := play.CommonPhases(season.Credits, tail, creditsMin); ok {
				// Where the learned credits' music starts, even before the window.
				if start := from + mm.StartB - mm.StartA; start > dur-creditsMax && start < dur {
					m.CreditsStart = j.refine(e, dur, start, from)
				}
				break
			}
		}
	}
	return m
}

// refine moves the start of e's end credits found by ear (audioStart) back to where the picture turned to text on
// black, listening further back (two minutes at a time, up to seven minutes from the end) while the black stretch
// starts at the start of what was listened to (heardFrom).
func (j *learnJob) refine(e *source.Episode, dur, audioStart, heardFrom float64) float64 {
	for {
		start, ok, further := creditsByPicture(j.blacks[e.UUID], audioStart, heardFrom)
		if !further || heardFrom-120 < dur-tailSteps[len(tailSteps)-1] || j.err() != nil {
			if ok {
				return start
			}
			return audioStart
		}
		j.piece(e, heardFrom-120, 120, true)
		heardFrom -= 120
	}
}

// slice returns the fingerprint values of fp from start for length seconds.
func slice(fp []uint32, start, length float64) []uint32 {
	i := max(0, int(start/play.FingerprintHop))
	k := min(len(fp), i+int(length/play.FingerprintHop))
	if i >= k {
		return nil
	}
	return append([]uint32(nil), fp[i:k]...)
}

// chapterAt returns the index of the chapter that starts within a second of at (-1: none). The first chapter,
// which starts at 0, does not count.
func chapterAt(chs []play.Chapter, at float64) int {
	for i, c := range chs {
		if i > 0 && c.Start > at-1 && c.Start < at+1 {
			return i
		}
	}
	return -1
}

// creditsChapterOf returns the start of the end credits when the file's last chapter looks like them: short, and at
// the very end of the episode.
func creditsChapterOf(chs []play.Chapter, duration float64) (float64, bool) {
	if len(chs) < 3 {
		return 0, false
	}
	last := chs[len(chs)-1]
	length := last.End - last.Start
	if length < creditsMin || length > 300 || (duration > 0 && last.End < duration-30) {
		return 0, false
	}
	return last.Start, true
}

// creditsByPicture returns the start of the end credits from the stretches of credits pages (text on black) seen
// in what was listened to (joined across windows). The music shared by every episode may start with colourful studio logos, after the
// episode's own credits: the credits are the black stretch that holds audioStart or ends just before it.
// ok: such a stretch of at least 20 s was found; further: what was listened to (from heardFrom) does not reach far
// enough before audioStart, or the stretch starts at its start (to within a key frame), so the credits may start
// earlier still.
func creditsByPicture(spans []play.Span, audioStart, heardFrom float64) (start float64, ok, further bool) {
	if heardFrom > audioStart-10 {
		return audioStart, false, true
	}
	spans = append([]play.Span(nil), spans...)
	sort.Slice(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	var joined []play.Span
	for _, sp := range spans {
		if n := len(joined); n > 0 && sp.Start <= joined[n-1].End+25 { // as play.creditsJoin
			joined[n-1].End = max(joined[n-1].End, sp.End)
			continue
		}
		joined = append(joined, sp)
	}
	best := -1.0
	for _, sp := range joined {
		if sp.End >= audioStart-15 && sp.Start <= audioStart+5 && sp.End-sp.Start >= 20 && (best < 0 || sp.Start < best) {
			best = sp.Start
		}
	}
	if best < 0 {
		return audioStart, false, false
	}
	return best, true, best <= heardFrom+10
}

// countingSource counts the bytes its streams deliver (the learning's data budget).
type countingSource struct {
	source.Source
	n      *atomic.Int64
	opened *atomic.Bool
}

func (c countingSource) Stream(r source.Ref) source.Stream {
	return countingStream{c.Source.Stream(r), c.n, c.opened}
}

type countingStream struct {
	source.Stream
	n      *atomic.Int64
	opened *atomic.Bool
}

func (c countingStream) Open(ctx context.Context, rng string) (*http.Response, error) {
	resp, err := c.Stream.Open(ctx, rng)
	if err == nil && resp != nil {
		c.opened.Store(true)
		resp.Body = countingBody{resp.Body, c.n}
	}
	return resp, err
}

type countingBody struct {
	io.ReadCloser
	n *atomic.Int64
}

func (b countingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.n.Add(int64(n))
	return n, err
}

// creditsEndPages returns the start of the end credits read from the picture alone: the last stretch of credits
// pages (creditsSpans: it starts on a sure page), at least 20 s long and reaching the end of the file (to within 40 s:
// a channel's logo, a last card). further: it starts at the start of what was listened to (from heardFrom), so the
// credits may start earlier still.
func creditsEndPages(spans []play.Span, dur, heardFrom float64) (start float64, ok, further bool) {
	spans = append([]play.Span(nil), spans...)
	sort.Slice(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	var joinedSpans []play.Span
	for _, sp := range spans {
		if n := len(joinedSpans); n > 0 && sp.Start <= joinedSpans[n-1].End+25 { // as play.creditsJoin
			joinedSpans[n-1].End = max(joinedSpans[n-1].End, sp.End)
			continue
		}
		joinedSpans = append(joinedSpans, sp)
	}
	if n := len(joinedSpans); n > 0 {
		last := joinedSpans[n-1]
		if last.End >= dur-40 && last.End-last.Start >= 20 {
			return last.Start, true, last.Start <= heardFrom+10
		}
	}
	return 0, false, false
}
