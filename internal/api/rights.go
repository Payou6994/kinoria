package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"kinoria/internal/store"
)

// Per-account rights (phase 4.2): a restricted account only sees and plays the allowed types (movies, series, TV)
// and provider categories. Filtering is done here, server side, for every list and for playback; the UI also
// hides what is useless (menus).

// hiddenTTL: lifetime of the hidden-titles computation for a list of denied categories.
const hiddenTTL = 5 * time.Minute

type hiddenCache struct {
	mu sync.Mutex
	m  map[string]hiddenEntry
}

type hiddenEntry struct {
	ids map[int64]bool
	at  time.Time
}

// viewer describes what the request's account is allowed to see.
type viewer struct {
	rights store.Rights
	maxAge int            // kids profile: maximum content age (0: adult)
	hidden map[int64]bool // titles whose versions are all in denied categories
	denied map[string]bool
	// unknown: what the denied categories hide could not be computed: nothing is shown.
	unknown bool
}

// hiddenTimeout bounds the computation of the hidden titles.
const hiddenTimeout = 30 * time.Second

func (s *Server) viewer(r *http.Request) viewer {
	rights := currentUser(r).Effective()
	v := viewer{rights: rights, maxAge: s.kidsAge(r), denied: map[string]bool{}}
	for _, c := range rights.DeniedCategories {
		v.denied[c] = true
	}
	if len(rights.DeniedCategories) == 0 {
		return v
	}
	key := strings.Join(rights.DeniedCategories, "\n")
	s.hidden.mu.Lock()
	e, ok := s.hidden.m[key]
	s.hidden.mu.Unlock()
	if !ok || time.Since(e.at) > hiddenTTL {
		// Not tied to the request: one that is abandoned must not decide for the next ones.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), hiddenTimeout)
		ids, err := s.st.HiddenTitles(ctx, rights.DeniedCategories)
		cancel()
		if err != nil {
			slog.Warn("rights: hidden titles not computed", "err", err)
			v.hidden, v.unknown = e.ids, !ok // the previous answer, if any; tried again at the next request
			return v
		}
		e = hiddenEntry{ids: ids, at: time.Now()}
		s.hidden.mu.Lock()
		if s.hidden.m == nil {
			s.hidden.m = map[string]hiddenEntry{}
		}
		s.hidden.m[key] = e
		s.hidden.mu.Unlock()
	}
	v.hidden = e.ids
	return v
}

// allows tells whether the account can see and play this title.
func (v viewer) allows(t *store.Title) bool {
	switch {
	case t == nil, v.unknown:
		return false
	case t.Kind == "movie" && v.rights.NoMovies, t.Kind == "series" && v.rights.NoSeries:
		return false
	case !store.KidsAllowed(t, v.maxAge):
		return false
	}
	return !v.hidden[t.ID]
}

// filter keeps the allowed titles (without copying when the account has no restriction).
func (v viewer) filter(items []store.Title) []store.Title {
	if !v.restricted() {
		return items
	}
	out := make([]store.Title, 0, len(items))
	for i := range items {
		if v.allows(&items[i]) {
			out = append(out, items[i])
		}
	}
	return out
}

// filterSources removes the versions published in a category denied to the account.
func (v viewer) filterSources(srcs []movieSource) []movieSource {
	if len(v.denied) == 0 {
		return srcs
	}
	out := srcs[:0:0]
	for _, s := range srcs {
		if !v.denied[s.Category] {
			out = append(out, s)
		}
	}
	return out
}

// allowsChannel tells whether the account can see and watch this channel.
func (v viewer) allowsChannel(c store.Channel) bool {
	if v.maxAge > 0 && !kidsChannel(c.Category, c.Name) {
		return false
	}
	return !v.rights.NoLive && !v.denied[c.Category]
}

// restricted: filtering is needed (account rights or kids profile).
func (v viewer) restricted() bool { return v.rights.Restricted() || v.maxAge > 0 }
