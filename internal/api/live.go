package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"kinoria/internal/play"
	"kinoria/internal/source"
	"kinoria/internal/store"
)

// Live TV (phase 3): channel list by category, relayed logos and favorites per profile.
// Neither the logo addresses nor anything identifying the provider reaches the browser: only the channel id.

type channelView struct {
	ID      int64     `json:"id"`
	Num     int       `json:"num,omitempty"`
	Name    string    `json:"name"`
	Logo    bool      `json:"logo,omitempty"` // logo available: /api/live/{id}/logo
	Archive bool      `json:"archive,omitempty"`
	Now     *slotView `json:"now,omitempty"`  // current program (program guide)
	Next    *slotView `json:"next,omitempty"` // next program
}

// slotView is a guide program, without its synopsis (channel list: lightweight response).
type slotView struct {
	Title string `json:"title"`
	Start int64  `json:"start"` // Unix seconds
	Stop  int64  `json:"stop"`
}

func slot(p *store.Programme) *slotView {
	if p == nil {
		return nil
	}
	return &slotView{Title: p.Title, Start: p.Start.Unix(), Stop: p.Stop.Unix()}
}

// nowNext separates the current program from the next one (the first may already be "next" if there is a gap).
func nowNext(progs []store.Programme, at time.Time) (now, next *store.Programme) {
	for i := range progs {
		p := &progs[i]
		if !p.Start.After(at) && p.Stop.After(at) {
			now = p
		} else if p.Start.After(at) && next == nil {
			next = p
		}
	}
	return now, next
}

type channelGroup struct {
	Name     string        `json:"name"`
	Channels []channelView `json:"channels"`
}

// live: GET /api/live — channels grouped by provider category, in provider order.
func (s *Server) live(w http.ResponseWriter, r *http.Request) {
	snap, err := s.liveSnap(r)
	if err != nil {
		fail(w, err)
		return
	}
	chs, guide, at := snap.chs, snap.guide, time.Now()
	v := s.viewer(r)
	groups := []channelGroup{}
	index := map[string]int{}
	for _, c := range chs {
		if !v.allowsChannel(c) {
			continue
		}
		i, ok := index[c.Category]
		if !ok {
			i = len(groups)
			index[c.Category] = i
			groups = append(groups, channelGroup{Name: c.Category, Channels: []channelView{}})
		}
		v := channelView{ID: c.Key, Num: c.Num, Name: c.Name, Logo: c.Logo != "", Archive: c.Archive}
		now, next := nowNext(guide[store.GuideKey(c)], at)
		v.Now, v.Next = slot(now), slot(next)
		groups[i].Channels = append(groups[i].Channels, v)
	}
	// Within each category, the channels this profile watches most come first; the provider's order otherwise.
	if u := currentUser(r); u != nil {
		if use, err := s.st.ChannelUse(r.Context(), u.ID, u.Profile); err == nil && len(use) > 0 {
			for _, g := range groups {
				slices.SortStableFunc(g.Channels, func(a, b channelView) int { return cmp.Compare(use[b.ID], use[a.ID]) })
			}
		}
	}
	writeJSON(w, map[string]any{"categories": groups})
}

// channelGuide: GET /api/live/{id}/guide — current and next program of a channel, with their synopsis.
func (s *Server) channelGuide(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	c, found, err := s.st.Channel(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	if !found || !s.viewer(r).allowsChannel(c) {
		http.NotFound(w, r)
		return
	}
	out := map[string]any{}
	at := time.Now()
	// ?at=<unix>: the programme airing then and the next one (a programme replayed from the archive, ticket #228).
	if v, err := strconv.ParseInt(r.URL.Query().Get("at"), 10, 64); err == nil && v > 0 && time.Since(time.Unix(v, 0)) < replayWindow {
		at = time.Unix(v, 0)
	}
	progs, err := s.st.ChannelNowNext(r.Context(), store.GuideKey(c), at)
	if err != nil {
		fail(w, err)
		return
	}
	now, next := nowNext(progs, at)
	if now != nil {
		out["now"] = now
	}
	if next != nil {
		out["next"] = next
	}
	writeJSON(w, out)
}

// channelLogo: GET /api/live/{id}/logo — channel logo, relayed from the source and kept one day by the browser.
func (s *Server) channelLogo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	c, found, err := s.st.Channel(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	src := s.app.Source()
	if !found || c.Logo == "" || src == nil || !s.viewer(r).allowsChannel(c) {
		http.NotFound(w, r)
		return
	}
	s.relayImage(w, r, src, c.Logo, logoWidth)
}

// relayImage serves an image from the provider or a third-party site (channel logo, poster) without giving its
// address to the browser: kept in memory, refused if it is not an image or if it is too large. width > 0: reduced
// to that width once, before being kept (shrinkImage).
func (s *Server) relayImage(w http.ResponseWriter, r *http.Request, src source.Source, u string, width int) {
	if e, ok := s.logos.get(u); ok {
		if e.data == nil {
			http.Error(w, "image indisponible", http.StatusBadGateway)
			return
		}
		imageHeaders(w, e.ct)
		_, _ = w.Write(e.data)
		return
	}
	resp, err := src.Image(r.Context(), u)
	if err != nil {
		if r.Context().Err() == nil {
			s.logos.put(u, logoEntry{}) // failure kept for a while: no new attempt on every display
		}
		http.Error(w, "image indisponible", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	ct := resp.Header.Get("Content-Type")
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxLogo+1))
	if err != nil || resp.StatusCode != http.StatusOK || !strings.HasPrefix(ct, "image/") || len(data) > maxLogo {
		s.logos.put(u, logoEntry{})
		http.Error(w, "image indisponible", http.StatusBadGateway)
		return
	}
	if width > 0 {
		data, ct = shrinkImage(data, ct, width)
	}
	s.logos.put(u, logoEntry{ct: ct, data: data})
	imageHeaders(w, ct)
	_, _ = w.Write(data)
}

// poster: GET /api/titles/{id}/poster — provider poster relayed (until TMDb replaced it).
func (s *Server) poster(w http.ResponseWriter, r *http.Request) {
	t := s.getTitle(w, r)
	if t == nil {
		return
	}
	src := s.app.Source()
	if t.ProviderPoster == "" || src == nil {
		http.NotFound(w, r)
		return
	}
	s.relayImage(w, r, src, t.ProviderPoster, 0)
}

// Channel logos kept in memory: they come from third-party sites, and each device requests hundreds of them.
const (
	maxLogo      = 512 << 10 // heavier logo: refused
	logoCacheMax = 32 << 20  // total memory of the kept logos
	logoTTL      = 24 * time.Hour
	logoFailTTL  = time.Hour
)

type logoEntry struct {
	ct   string
	data []byte // nil: failure
	at   time.Time
}

type logoCache struct {
	mu   sync.Mutex
	m    map[string]logoEntry
	size int
}

func (c *logoCache) get(url string) (logoEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[url]
	if !ok {
		return e, false
	}
	ttl := logoTTL
	if e.data == nil {
		ttl = logoFailTTL
	}
	if time.Since(e.at) > ttl {
		c.size -= len(e.data)
		delete(c.m, url)
		return e, false
	}
	return e, true
}

func (c *logoCache) put(url string, e logoEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]logoEntry{}
	}
	if c.size+len(e.data) > logoCacheMax {
		// Full: start from scratch (logos come back quickly, and memory stays bounded without fine-grained accounting).
		c.m, c.size = map[string]logoEntry{}, 0
	}
	if old, ok := c.m[url]; ok {
		c.size -= len(old.data)
	}
	e.at = time.Now()
	c.m[url] = e
	c.size += len(e.data)
}

// imageHeaders prepares the response of an image relayed from the source. The image comes from a third party: an
// SVG could contain script, run on Kinoria's address if opened directly. The security policy forbids it.
func imageHeaders(w http.ResponseWriter, contentType string) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
}

// channelFavorites: GET /api/profiles/{pid}/channels/favorites — ids of the profile's favorite channels.
func (s *Server) channelFavorites(w http.ResponseWriter, r *http.Request) {
	pid, ok := s.ownedProfile(w, r)
	if !ok {
		return
	}
	ids, err := s.st.ChannelFavorites(r.Context(), pid)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, ids)
}

// setChannelFavorite: PUT / DELETE /api/profiles/{pid}/channels/favorites/{id}.
func (s *Server) setChannelFavorite(fav bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pid, ok := s.ownedProfile(w, r)
		if !ok {
			return
		}
		id, ok := pathID(r, "id")
		if !ok {
			http.Error(w, "id invalide", http.StatusBadRequest)
			return
		}
		found, err := s.st.SetChannelFavorite(r.Context(), pid, id, fav)
		if err != nil {
			fail(w, err)
			return
		}
		if !found {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// liveStream: GET /api/live/{id}/stream — channel stream converted for the browser.
// A channel watched by several viewers uses only one connection at the provider (play.Hub): only opening it
// reserves a connection, released when the last viewer leaves.
func (s *Server) liveStream(w http.ResponseWriter, r *http.Request) {
	w = &sentWriter{ResponseWriter: w, admin: isAdmin(r)}
	id, ok := pathID(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	c, found, err := s.st.Channel(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	if !found || !s.viewer(r).allowsChannel(c) {
		http.NotFound(w, r)
		return
	}
	src := s.app.Source()
	if src == nil {
		http.Error(w, "aucune source n'est configurée", http.StatusServiceUnavailable)
		return
	}
	if _, ok := src.(source.Live); !ok {
		http.Error(w, "cette source ne propose pas la TV en direct", http.StatusNotImplemented)
		return
	}
	r, done, ok := s.track(w, r, fmt.Sprintf("%d:live:%d", userID(r), c.Key), "la chaîne "+c.Name,
		store.HistoryEntry{Kind: "live", TitleID: c.Key, Name: c.Name})
	if !ok {
		return
	}
	defer done()
	// Versions of the channel (same guide id): those of the same source serve as fallbacks under the same
	// connection (FHD → HD → SD); those of other sources take over when this source has no free connection left
	// (several providers).
	var others []store.Channel
	if vs, err := s.st.ChannelVersions(r.Context(), c); err == nil {
		viewer := s.viewer(r)
		for _, v := range vs {
			if viewer.allowsChannel(v) {
				others = append(others, v)
			}
		}
	}
	tried := map[int64]bool{}
	for {
		sid, _ := store.DecodeKey(c.Key)
		tried[sid] = true
		candidates := []store.Channel{c}
		var elsewhere []store.Channel
		for _, v := range others {
			if vs, _ := store.DecodeKey(v.Key); vs == sid {
				candidates = append(candidates, v)
			} else if !tried[vs] {
				elsewhere = append(elsewhere, v)
			}
		}
		slices.SortStableFunc(candidates[1:], func(a, b store.Channel) int { return qualityRank(a.Name) - qualityRank(b.Name) })
		ch := c
		open := func(ctx context.Context) (io.ReadCloser, func(), error) {
			release, err := s.liveLease(r.WithContext(ctx), ch.Key, "la chaîne "+ch.Name)
			if err != nil {
				return nil, nil, err
			}
			// The connection lives with the broadcast, not with the request of whoever opened it. Cut or blocked by the
			// provider, the channel is reopened under the same reservation (play.Resilient: never two connections).
			body, err := play.NewResilient(ctx, ch.Name, versionOpener(src, candidates))
			if err != nil {
				release()
				return nil, nil, err
			}
			return body, release, nil
		}
		if r.URL.Query().Get("direct") == "1" {
			// Native player (Kinoria TV): the original channel, without conversion (5.1 audio, deinterlacing by the TV).
			err = s.play.ServeLiveDirect(w, r, strconv.FormatInt(ch.Key, 10), open)
		} else {
			hw := s.hardware()
			err = s.play.ServeLive(w, r, strconv.FormatInt(ch.Key, 10), open,
				play.LiveOpts{GPU: hw.Available, Device: hw.Device, NoHEVC: r.URL.Query().Get("hevc") == "0"})
		}
		var refused errLiveRefused
		busy := errors.As(err, &refused) || errors.Is(err, source.ErrBusy)
		if busy && !started(w) && len(elsewhere) > 0 {
			// Same channel at another source, the best placed in the order of preference.
			slices.SortStableFunc(elsewhere, func(a, b store.Channel) int {
				sa, _ := store.DecodeKey(a.Key)
				sb, _ := store.DecodeKey(b.Key)
				if d := s.app.SourceRank(sa) - s.app.SourceRank(sb); d != 0 {
					return d
				}
				return qualityRank(a.Name) - qualityRank(b.Name)
			})
			slog.Info("live: source busy, other source", "channel", c.Name, "version", elsewhere[0].Name)
			c = elsewhere[0]
			continue
		}
		switch {
		case errors.As(err, &refused):
			http.Error(w, refused.msg, http.StatusConflict)
		case err != nil:
			playError(w, err)
		}
		return
	}
}

// scheduleHours: maximum length of a grid requested at once.
const scheduleHours = 6

type scheduleRow struct {
	channelView
	Programmes []store.Programme `json:"programmes"`
}

// schedule: GET /api/live/schedule?cat=…&from=…&hours=… — program grid of the channels of a category (of all
// channels: ?all=1; of the profile's favorites: ?fav=<pid>) between from (Unix seconds, default: now) and
// from + hours.
func (s *Server) schedule(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from := time.Now()
	if v, err := strconv.ParseInt(q.Get("from"), 10, 64); err == nil && v > 0 {
		from = time.Unix(v, 0)
	}
	hours, err := strconv.Atoi(q.Get("hours"))
	if err != nil || hours <= 0 || hours > scheduleHours {
		hours = 3
	}
	to := from.Add(time.Duration(hours) * time.Hour)
	chs, err := s.st.Channels(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	v := s.viewer(r)
	allowed := chs[:0:0]
	for _, c := range chs {
		if v.allowsChannel(c) {
			allowed = append(allowed, c)
		}
	}
	chs = allowed
	var pick []store.Channel
	if q.Get("all") == "1" {
		pick = chs // already in provider number order
	} else if fav := q.Get("fav"); fav != "" {
		r.SetPathValue("pid", fav)
		pid, ok := s.ownedProfile(w, r)
		if !ok {
			return
		}
		ids, err := s.st.ChannelFavorites(r.Context(), pid)
		if err != nil {
			fail(w, err)
			return
		}
		byKey := make(map[int64]store.Channel, len(chs))
		for _, c := range chs {
			byKey[c.Key] = c
		}
		for _, id := range ids {
			if c, ok := byKey[id]; ok {
				pick = append(pick, c)
			}
		}
	} else {
		cat := q.Get("cat")
		for _, c := range chs {
			if c.Category == cat {
				pick = append(pick, c)
			}
		}
	}
	keys := make([]string, len(pick))
	for i, c := range pick {
		keys[i] = store.GuideKey(c)
	}
	progs, err := s.st.Schedule(r.Context(), keys, from, to)
	if err != nil {
		fail(w, err)
		return
	}
	rows := make([]scheduleRow, 0, len(pick))
	for i, c := range pick {
		p := progs[keys[i]]
		if p == nil {
			p = []store.Programme{}
		}
		rows = append(rows, scheduleRow{channelView: channelView{ID: c.Key, Num: c.Num, Name: c.Name, Logo: c.Logo != "", Archive: c.Archive}, Programmes: p})
	}
	writeJSON(w, map[string]any{"from": from.Unix(), "to": to.Unix(), "channels": rows})
}

// qualityRank: order of preference of a channel's fallback versions, from its name.
func qualityRank(name string) int {
	n := " " + strings.ToUpper(name) + " "
	switch {
	case strings.Contains(n, " FHD ") || strings.Contains(n, " 1080"):
		return 0
	case strings.Contains(n, " HD "):
		return 1
	case strings.Contains(n, " SD "):
		return 2
	}
	return 3
}

// versionOpener opens the channel, or failing that one of its other versions (failover), one at a time: one
// connection at most. The version that answers is kept for the following resumes. A "busy connections" refusal is
// not a channel failure: it is returned as is, without trying the others.
func versionOpener(src source.Source, candidates []store.Channel) func(ctx context.Context) (io.ReadCloser, error) {
	streams := make([]source.Stream, len(candidates))
	for i, c := range candidates {
		streams[i] = src.Stream(source.Ref{Kind: "live", ID: strconv.FormatInt(c.Key, 10), Container: "ts"})
	}
	current := 0
	return func(ctx context.Context) (io.ReadCloser, error) {
		var first error
		for k := range streams {
			i := (current + k) % len(streams)
			resp, err := streams[i].Open(ctx, "")
			if err == nil {
				if i != current {
					slog.Warn("live: failover to another version", "channel", candidates[current].Name, "version", candidates[i].Name)
					play.RecordRelay(play.RelayEvent{Kind: play.EventFallback, Name: candidates[current].Name, Other: candidates[i].Name})
					current = i
				}
				return resp.Body, nil
			}
			if first == nil {
				first = err
			}
			if errors.Is(err, source.ErrBusy) || ctx.Err() != nil {
				return nil, err
			}
		}
		return nil, first
	}
}

// liveSnapshot: channels and now/next programmes, shared by every client for liveTTL (each client
// reloads the list every 2 min, and the guide query reads the whole day).
type liveSnapshot struct {
	chs   []store.Channel
	guide map[string][]store.Programme
	at    time.Time
}

const liveTTL = 30 * time.Second

func (s *Server) liveSnap(r *http.Request) (*liveSnapshot, error) {
	s.mu.Lock()
	snap := s.liveCache
	s.mu.Unlock()
	if snap != nil && time.Since(snap.at) < liveTTL {
		return snap, nil
	}
	chs, err := s.st.Channels(r.Context())
	if err != nil {
		return nil, err
	}
	at := time.Now()
	// A programme ending within liveTTL may leave the « next » slot empty for those few seconds (nowNext).
	guide, err := s.st.NowNext(r.Context(), at)
	if err != nil {
		return nil, err
	}
	snap = &liveSnapshot{chs: chs, guide: guide, at: at}
	s.mu.Lock()
	s.liveCache = snap
	s.mu.Unlock()
	return snap, nil
}
