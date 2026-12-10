package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"kinoria/internal/store"
)

// Current activity (phase 4.3): each playback (movie, episode, channel) is registered for as long as it lasts, with
// who watches what and on which device. The administrator can stop it: its requests are cut and it cannot resume
// right away (the player would retry otherwise).

// stopHold: how long a playback stopped by the administrator cannot resume.
const stopHold = 30 * time.Second

// errStoppedMsg: message returned to the player whose playback was stopped.
const errStoppedMsg = "Cette lecture a été arrêtée par l'administrateur du serveur."

type activity struct {
	mu      sync.Mutex
	m       map[string]*playing  // playback key → playback
	stopped map[string]time.Time // playback key → stopped by the administrator
	done    func(playing)        // playback finished (history); called outside the lock
}

// playing is an ongoing playback; several requests can serve it (seeks, resume).
type playing struct {
	ID      string    `json:"id"`
	User    string    `json:"user"`
	What    string    `json:"what"`
	Device  string    `json:"device"`
	Address string    `json:"address"`
	Since   time.Time `json:"since"`

	key  string
	reqs map[int]context.CancelFunc
	next int
	hist store.HistoryEntry // for the history: account, type, title or channel, episode
}

// begin registers a playback request; false if this playback was just stopped by the administrator.
func (a *activity) begin(key string, p playing, cancel context.CancelFunc) (int, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if at, ok := a.stopped[key]; ok {
		if time.Since(at) < stopHold {
			return 0, false
		}
		delete(a.stopped, key)
	}
	if a.m == nil {
		a.m = map[string]*playing{}
	}
	cur := a.m[key]
	if cur == nil {
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		p.ID, p.key, p.Since, p.reqs = hex.EncodeToString(b), key, time.Now(), map[int]context.CancelFunc{}
		cur = &p
		a.m[key] = cur
	}
	cur.next++
	cur.reqs[cur.next] = cancel
	return cur.next, true
}

// end removes a request; the playback disappears with its last request.
func (a *activity) end(key string, req int) {
	a.mu.Lock()
	cur := a.m[key]
	if cur == nil {
		a.mu.Unlock()
		return
	}
	delete(cur.reqs, req)
	finished := len(cur.reqs) == 0
	if finished {
		delete(a.m, key)
	}
	a.mu.Unlock()
	if finished && a.done != nil {
		a.done(*cur)
	}
}

// stop cuts all the requests of a playback; false if it is unknown (already finished).
func (a *activity) stop(id string) bool {
	a.mu.Lock()
	var found *playing
	for key, p := range a.m {
		if p.ID != id {
			continue
		}
		for _, cancel := range p.reqs {
			cancel()
		}
		delete(a.m, key)
		if a.stopped == nil {
			a.stopped = map[string]time.Time{}
		}
		a.stopped[key] = time.Now()
		found = p
		break
	}
	a.mu.Unlock()
	if found != nil && a.done != nil {
		a.done(*found)
	}
	return found != nil
}

func (a *activity) list() []playing {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]playing, 0, len(a.m))
	for _, p := range a.m {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Since.Before(out[j].Since) })
	return out
}

// track registers the playback request in the activity and makes it stoppable. On refusal (playback stopped by
// the administrator shortly before), the response is written and ok is false. done removes the request.
func (s *Server) track(w http.ResponseWriter, r *http.Request, key, what string, h store.HistoryEntry) (*http.Request, func(), bool) {
	ctx, cancel := context.WithCancel(r.Context())
	name := "quelqu'un"
	if u := currentUser(r); u != nil {
		name = u.Username
		h.UserID, h.ProfileID = u.ID, u.Profile
	}
	h.Key, h.Username = key, name
	h.Device = deviceName(r.UserAgent())
	req, ok := s.activity.begin(key, playing{User: name, What: what, Device: h.Device, Address: clientAddr(r), hist: h}, cancel)
	if !ok {
		cancel()
		http.Error(w, errStoppedMsg, http.StatusConflict)
		return nil, nil, false
	}
	return r.WithContext(ctx), func() {
		s.activity.end(key, req)
		cancel()
	}, true
}

// userID: id of the request's account (0 without an account).
func userID(r *http.Request) int64 {
	if u := currentUser(r); u != nil {
		return u.ID
	}
	return 0
}

// recordHistory records a finished playback (at least a few seconds: an aborted attempt does not count).
func (s *Server) recordHistory(p playing) {
	end := time.Now()
	if end.Sub(p.Since) < 5*time.Second {
		return
	}
	h := p.hist
	h.StartedAt, h.EndedAt = p.Since.Unix(), end.Unix()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.st.AddHistory(ctx, h); err != nil {
			slog.Warn("playback history", "err", err)
		}
	}()
}

// activityList: GET /api/admin/activity — ongoing playbacks.
func (s *Server) activityList(w http.ResponseWriter, r *http.Request) {
	list := s.activity.list() // copies: translation does not touch the in-memory activity
	for i := range list {
		list[i].What = tr(r, list[i].What)
	}
	if l, ok := s.learningActivity(r); ok { // Kinoria holds the provider connection to learn credits ahead
		list = append(list, l)
	}
	writeJSON(w, list)
}

// activityStop: DELETE /api/admin/activity/{id} — stops a playback.
func (s *Server) activityStop(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("id") == learningID {
		s.learning.yield() // stops this step; the learning goes on later, when the connection is free
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !s.activity.stop(r.PathValue("id")) {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// clientAddr: device address (the one passed by the reverse proxy if there is one).
func clientAddr(r *http.Request) string { return clientIP(r) }

// deviceName summarizes the device from the User-Agent ("Kinoria TV", "Chrome · Windows"…).
func deviceName(ua string) string {
	if strings.Contains(ua, "KinoriaTV") {
		return "Kinoria TV"
	}
	if strings.Contains(ua, "ExoPlayer") || strings.Contains(ua, "AndroidXMedia3") {
		return "Kinoria TV (lecteur)"
	}
	// iPhone and iPad app: its page, and its native player (which sends « KinoriaiOS player »).
	if strings.Contains(ua, "KinoriaiOS player") {
		return "Kinoria iOS (lecteur)"
	}
	if strings.Contains(ua, "KinoriaiOS") {
		return "Kinoria iOS"
	}
	browser := ""
	switch {
	case strings.Contains(ua, "Edg/"):
		browser = "Edge"
	case strings.Contains(ua, "OPR/"):
		browser = "Opera"
	case strings.Contains(ua, "Firefox/"):
		browser = "Firefox"
	case strings.Contains(ua, "Chrome/"):
		browser = "Chrome"
	case strings.Contains(ua, "Safari/"):
		browser = "Safari"
	}
	system := ""
	switch {
	case strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPad"):
		system = "iOS"
	case strings.Contains(ua, "Android"):
		system = "Android"
	case strings.Contains(ua, "Windows"):
		system = "Windows"
	case strings.Contains(ua, "Mac OS X"):
		system = "macOS"
	case strings.Contains(ua, "Linux"):
		system = "Linux"
	}
	switch {
	case browser != "" && system != "":
		return browser + " · " + system
	case browser != "":
		return browser
	case system != "":
		return system
	}
	return "Appareil inconnu"
}

// historyList: GET /api/admin/history?user=<id> — latest playbacks (300 at most), of one account or all.
func (s *Server) historyList(w http.ResponseWriter, r *http.Request) {
	uid, _ := strconv.ParseInt(r.URL.Query().Get("user"), 10, 64)
	list, err := s.st.History(r.Context(), uid, 300)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, list)
}

// topWatched: GET /api/admin/top?days=30 — most watched titles and channels (0: all time).
func (s *Server) topWatched(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	since := time.Unix(0, 0)
	if days > 0 {
		since = time.Now().AddDate(0, 0, -days)
	}
	list, err := s.st.TopWatched(r.Context(), since, 20)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, list)
}
