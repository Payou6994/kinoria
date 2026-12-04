package api

import (
	"errors"
	"net/http"
	"sort"
	"strconv"

	"kinoria/internal/source"
	"kinoria/internal/store"
)

// Failover between sources (ticket #28): when the source of the chosen version has no free connection left (or its
// provider refuses the stream), playback moves to the same work at another source, the best ranked among those
// not tried yet. First come keeps it: an ongoing playback is never cut.

// refSource: source (no. 1, 2…) of a stream to play, from its key.
func refSource(ref source.Ref) int64 {
	n, err := strconv.ParseInt(ref.ID, 10, 64)
	if err != nil {
		return 1
	}
	sid, _ := store.DecodeKey(n)
	return sid
}

// withSource: the same request, with the version forced (?source=).
func withSource(r *http.Request, id int64) *http.Request {
	r2 := r.Clone(r.Context())
	q := r2.URL.Query()
	q.Set("source", strconv.FormatInt(id, 10))
	r2.URL.RawQuery = q.Encode()
	return r2
}

// alternative: publication of the title at a source not tried yet (administrator preference first, then the
// best ranked of that source's versions). ok is false if there is none.
func (s *Server) alternative(r *http.Request, t *store.Title, src source.Source, tried map[int64]bool) (int64, bool) {
	streams, err := s.st.Streams(r.Context(), t.ID)
	if err != nil {
		return 0, false
	}
	denied := s.viewer(r).denied
	var keys []int64
	for _, st := range streams {
		sid, _ := store.DecodeKey(st.Key)
		if !tried[sid] && !denied[st.Category] && s.app.SourceByID(sid) != nil {
			keys = append(keys, st.Key)
		}
	}
	if len(keys) == 0 {
		return 0, false
	}
	// Best ranked versions first (same order as the default choice), then by preferred source.
	rank := map[int64]int{}
	if t.Kind == "movie" {
		if srcs, err := s.loadSources(r.Context(), t, src); err == nil {
			runtime, _ := s.st.Runtime(r.Context(), t.ID)
			for i, v := range sourceViews(s.viewer(r).filterSources(srcs), s.versionRules(), capsOf(r), runtime) {
				rank[v.ID] = i
			}
		}
	}
	sort.SliceStable(keys, func(i, j int) bool {
		si, _ := store.DecodeKey(keys[i])
		sj, _ := store.DecodeKey(keys[j])
		if a, b := s.app.SourceRank(si), s.app.SourceRank(sj); a != b {
			return a < b
		}
		ri, oki := rank[keys[i]]
		rj, okj := rank[keys[j]]
		if oki != okj {
			return oki
		}
		return ri < rj
	})
	return keys[0], true
}

// started tells whether the response has already begun (a failover is then no longer possible).
func started(w http.ResponseWriter) bool {
	sw, ok := w.(*sentWriter)
	return ok && sw.sent
}

// failover reserves a connection for a movie or a series (what: "movie:<id>", "series:<id>") and plays it; a
// source that is busy or refuses the stream before anything was sent hands over to the same work at another source.
// prepare is called for each source tried (the request then carries ?source=): it gives the stream to play and the
// function that plays it, or the error to show.
func (s *Server) failover(w http.ResponseWriter, r *http.Request, t *store.Title, src source.Source, what, label string,
	prepare func(r *http.Request) (source.Ref, func() error, error)) {
	refused, err := runFailover(failoverSteps{
		prepare: func() (int64, func() error, error) {
			target, serve, err := prepare(r)
			return refSource(target), serve, err
		},
		lease: func(sid int64) (func(), string, bool) { return s.tryLease(r, what, label, sid) },
		next: func(tried map[int64]bool) bool {
			alt, ok := s.alternative(r, t, src, tried)
			if ok {
				r = withSource(r, alt)
			}
			return ok
		},
		started: func() bool { return started(w) },
	})
	switch {
	case refused != "":
		http.Error(w, refused, http.StatusConflict)
	case err != nil:
		playError(w, err)
	}
}

// failoverSteps: what the failover loop needs, separated from HTTP so it can be tested on its own.
type failoverSteps struct {
	prepare func() (sid int64, serve func() error, err error) // the stream at the source currently chosen
	lease   func(sid int64) (release func(), msg string, busy bool)
	next    func(tried map[int64]bool) bool // moves to another source not tried yet; false if there is none
	started func() bool                     // the response has begun: no failover any more
}

// runFailover reserves and plays, moving to another source when the current one is busy (no free connection) or
// refuses the stream before anything was sent. refused: the message of a reservation refused everywhere (HTTP 409);
// err: the playback error otherwise.
func runFailover(f failoverSteps) (refused string, err error) {
	tried := map[int64]bool{}
	for {
		sid, serve, err := f.prepare()
		if err != nil {
			return "", err
		}
		release, msg, busy := f.lease(sid)
		if release == nil {
			tried[sid] = true
			if busy && f.next(tried) {
				continue
			}
			return msg, nil
		}
		// Released even on a panic (recovered by net/http): a lost reservation blocked the connection until restart.
		err = func() error {
			defer release()
			return serve()
		}()
		if errors.Is(err, source.ErrBusy) && !f.started() {
			tried[sid] = true
			if f.next(tried) {
				continue
			}
		}
		return "", err
	}
}
