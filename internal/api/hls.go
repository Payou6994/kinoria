package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"kinoria/internal/play"
)

// HLS playback for Safari and the iOS app (see play/hls.go). A stream request with ?hls=1 opens a session: the
// usual playback (shared connection, activity tracking, conversion, subtitles) is started internally and its
// fragmented MP4 is cut into segments, served by /api/hls/{sid}/{file}. The session stops when the player closes
// (DELETE), when it no longer requests anything, or at the end of the stream.

const (
	hlsIdleVOD  = 5 * time.Minute  // paused movie: the session (and the connection) stays open for a while
	hlsIdleLive = 45 * time.Second // live TV: the player reloads the playlist every few seconds
	hlsKeep     = 20               // segments kept behind the last one requested (movie)
	// hlsAhead: segments of a movie converted ahead of the last one requested (4 s each: ten minutes). Beyond, the
	// conversion waits (paused player): it used to fill the temporary folder with the rest of the film.
	// The provider connection may close meanwhile; ffmpeg reopens it at the right offset (-reconnect).
	hlsAhead    = 150
	hlsStartMax = 45 * time.Second // maximum delay for the first segment
)

type hlsSession struct {
	id, key string
	uid     int64
	cookie  string // session cookie of the request that opened it: stopped at that session's sign-out
	dir     string
	live    bool
	cancel  context.CancelFunc
	done    chan struct{}
	last    atomic.Int64 // last player request (Unix nano)
	played  atomic.Int64 // number of the last segment requested by the player (movie)

	mu       sync.Mutex
	pruned   int    // segments deleted up to this number (excluded)
	lastList []byte // last complete playlist
}

func (s *hlsSession) touch() { s.last.Store(time.Now().UnixNano()) }

// playlist reads the playlist. ffmpeg rewrites it in place at each segment: a read that happens during the
// write gives a truncated list, then replaced by the last complete version.
func (s *hlsSession) playlist() []byte {
	data, err := os.ReadFile(filepath.Join(s.dir, play.HLSMedia)) // #nosec G304 -- session temporary directory
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil && bytes.HasPrefix(data, []byte("#EXTM3U\n")) && bytes.HasSuffix(data, []byte("\n")) && bytes.Contains(data, []byte("#EXTINF")) {
		if !s.live {
			// Movie: the playlist grows as the conversion goes (with no announced end); without this hint, the player
			// would start near its end as for a live stream, and catch up with the conversion.
			data = bytes.Replace(data, []byte("#EXTM3U\n"), []byte("#EXTM3U\n#EXT-X-START:TIME-OFFSET=0,PRECISE=YES\n"), 1)
		}
		s.lastList = data
	}
	return s.lastList
}

func (s *hlsSession) idle() time.Duration { return time.Since(time.Unix(0, s.last.Load())) }

// prune deletes the segments of a movie already played (the player does not go back: a seek opens a new session).
func (s *hlsSession) prune(current int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ; s.pruned < current-hlsKeep; s.pruned++ {
		_ = os.Remove(filepath.Join(s.dir, segName(s.pruned)))
	}
}

// newest returns the number of the newest segment written (-1: none yet).
func (s *hlsSession) newest() int {
	entries, _ := os.ReadDir(s.dir)
	n := -1
	for _, e := range entries {
		if v, ok := play.HLSSegment(e.Name()); ok && v > n {
			n = v
		}
	}
	return n
}

// hold makes the conversion of a movie wait while it is hlsAhead segments ahead of the player (checked at most
// once a second), until the player catches up or the session ends.
func (s *hlsSession) hold(ctx context.Context) {
	for s.newest()-int(s.played.Load()) > hlsAhead {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func segName(n int) string {
	b := []byte("seg00000.m4s")
	for i := 7; i >= 3 && n > 0; i-- {
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b)
}

type hlsManager struct {
	mu       sync.Mutex
	sessions map[string]*hlsSession
	reaper   sync.Once
}

func (m *hlsManager) get(id string) *hlsSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[id]
}

// stopKey stops the same player's previous session (seek, track change) and waits until it has released its
// connection before opening another one.
func (m *hlsManager) stopKey(key string) {
	m.mu.Lock()
	var old []*hlsSession
	for _, s := range m.sessions {
		if s.key == key {
			old = append(old, s)
		}
	}
	m.mu.Unlock()
	for _, s := range old {
		s.cancel()
		select {
		case <-s.done:
		case <-time.After(5 * time.Second):
		}
	}
}

// stopUser stops the sessions of an account (password changed, account modified or deleted), or only those opened by
// one sign-in session (cookie not empty: sign-out). Previously, they went on being served.
func (m *hlsManager) stopUser(uid int64, cookie string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		if s.uid == uid && (cookie == "" || s.cookie == cookie) {
			s.cancel()
		}
	}
}

// stopAll stops every session (backup restored: accounts and sessions replaced).
func (m *hlsManager) stopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		s.cancel()
	}
}

// reap stops abandoned sessions (player closed without notice) and cleans up the directories of a previous startup.
func (m *hlsManager) startReaper() {
	m.reaper.Do(func() {
		if old, err := filepath.Glob(filepath.Join(os.TempDir(), "kinoria-hls-*")); err == nil {
			for _, d := range old {
				_ = os.RemoveAll(d)
			}
		}
		go func() {
			for range time.Tick(15 * time.Second) {
				m.mu.Lock()
				for _, s := range m.sessions {
					if (s.live && s.idle() > hlsIdleLive) || (!s.live && s.idle() > hlsIdleVOD) {
						s.cancel()
					}
				}
				m.mu.Unlock()
			}
		}()
	})
}

// hlsable adds HLS playback (?hls=1) to a stream route.
func (s *Server) hlsable(h http.HandlerFunc, live bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("hls") != "1" {
			h(w, r)
			return
		}
		s.hlsStart(w, r, h, live)
	}
}

// hlsStart opens a session and answers {url, id} as soon as the first segment is ready, or the playback error.
func (s *Server) hlsStart(w http.ResponseWriter, r *http.Request, h http.HandlerFunc, live bool) {
	m := &s.hls
	m.startReaper()
	uid := userID(r)
	key := strconv.FormatInt(uid, 10) + "|" + playerID(r) + "|" + r.URL.Path // another device keeps its own session
	m.stopKey(key)

	dir, err := os.MkdirTemp("", "kinoria-hls-")
	if err != nil {
		fail(w, err)
		return
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	// The session lasts beyond this request: detached context (the signed-in account stays in its values).
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	sess := &hlsSession{id: hex.EncodeToString(b), key: key, uid: uid, dir: dir, live: live, cancel: cancel, done: make(chan struct{})}
	if c, err := r.Cookie(sessionCookie); err == nil {
		sess.cookie = c.Value
	}
	sess.touch()
	m.mu.Lock()
	if m.sessions == nil {
		m.sessions = map[string]*hlsSession{}
	}
	m.sessions[sess.id] = sess
	m.mu.Unlock()
	slog.Info("hls: session opened", "id", sess.id[:8], "stream", r.URL.Path) // without the query: a playback token (?t=) has no business in the logs

	in := r.Clone(ctx)
	q := in.URL.Query()
	q.Del("hls")
	if !live {
		q.Set("hlsaudio", "1") // original audio kept when Safari and iOS play it (see appleAudio)
	} else {
		q.Del("hlsaudio")
	}
	in.URL.RawQuery = q.Encode()
	in.RequestURI = in.URL.RequestURI()
	in.Header.Del("Range")
	in.Header.Del("Accept-Encoding")

	segDone := make(chan struct{}) // segmenting finished (end of stream or error)
	var segErr error               // segmenting error, readable after segDone
	pr, pw := io.Pipe()
	rw := &pipeResponse{header: http.Header{}, pw: pw, ready: make(chan struct{})}
	if !live {
		rw.hold = func() { sess.hold(ctx) }
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		// Outside net/http's own recovery: a panic here stopped the whole server (every viewer cut).
		defer func() {
			if v := recover(); v != nil {
				slog.Error("hls: playback panic", "panic", v, "stack", string(debug.Stack()))
			}
			rw.finish()
			_ = pw.Close()
		}()
		h(rw, in)
	}()
	go func() {
		defer wg.Done()
		// File bitrate announced by the internal playback (header written before the first bytes read here).
		bitrate := func() int {
			n, _ := strconv.Atoi(rw.header.Get("Kinoria-Bitrate"))
			return n * 1000
		}
		if err := play.Segment(ctx, pr, dir, live, bitrate); err != nil {
			slog.Warn("hls", "err", err)
			segErr = err
		}
		close(segDone)
		_ = pr.Close() // segmenting stopped: the internal playback fails on write and releases its connection
	}()
	go func() {
		// Stream fully segmented: the segments remain served until the player closes (DELETE) or goes idle; the
		// provider connection, for its part, is already released.
		wg.Wait()
		<-ctx.Done()
		m.mu.Lock()
		delete(m.sessions, sess.id)
		m.mu.Unlock()
		_ = os.RemoveAll(dir)
		slog.Info("hls: session closed", "id", sess.id[:8])
		close(sess.done)
	}()

	select {
	case <-rw.ready:
	case <-time.After(hlsStartMax):
	case <-r.Context().Done():
		cancel()
		return
	}
	if code := rw.code(); code >= 400 || code == 0 {
		cancel()
		if code == 0 {
			code = http.StatusBadGateway
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(code)
		_, _ = w.Write(rw.errBody())
		return
	}
	// First segment: the playlist is readable as soon as it describes one.
	deadline := time.Now().Add(hlsStartMax)
	for {
		if data, err := os.ReadFile(filepath.Join(dir, play.HLSMedia)); err == nil && bytes.Contains(data, []byte("#EXTINF")) { // #nosec G304 -- session temporary directory
			break
		}
		select {
		case <-segDone:
			if data, err := os.ReadFile(filepath.Join(dir, play.HLSMedia)); err == nil && bytes.Contains(data, []byte("#EXTINF")) { // #nosec G304 -- session temporary directory
				continue
			}
			cancel()
			msg := "La conversion s'est arrêtée avant le premier segment."
			if b := rw.errBody(); len(b) > 0 {
				msg = string(b)
			} else if segErr != nil && isAdmin(r) {
				// Technical detail for the administrator (ffmpeg message, without address: the input is a pipe).
				msg += " " + segErr.Error()
			}
			http.Error(w, msg, http.StatusBadGateway)
			return
		case <-r.Context().Done():
			cancel()
			return
		case <-time.After(200 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			cancel()
			http.Error(w, "La conversion met trop de temps à démarrer.", http.StatusGatewayTimeout)
			return
		}
	}
	sess.touch()
	// audio: audio processing (aac, copy, surround), for the player label; empty for live TV.
	writeJSON(w, map[string]string{"id": sess.id, "url": "/api/hls/" + sess.id + "/" + play.HLSPlaylist, "audio": rw.header.Get("Kinoria-Audio")})
}

// hlsFile: GET /api/hls/{sid}/{file} — playlist and segments of a session. No cookie required (iOS video
// player): the session id, impossible to guess, is enough; another signed-in account has no access to it.
func (s *Server) hlsFile(w http.ResponseWriter, r *http.Request) {
	sess := s.hls.get(r.PathValue("sid"))
	name := r.PathValue("file")
	if sess == nil || !play.HLSFile(name) || (userID(r) != 0 && sess.uid != userID(r)) {
		http.NotFound(w, r)
		return
	}
	sess.touch()
	switch {
	case name == play.HLSPlaylist || name == play.HLSMedia:
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
		// HEVC video: the master playlist (codec, HDR) first; the player then requests the segment playlist.
		if name == play.HLSPlaylist {
			if master, err := os.ReadFile(filepath.Join(sess.dir, play.HLSMaster)); err == nil { // #nosec G304 -- session temporary directory
				_, _ = w.Write(master)
				return
			}
		}
		data := sess.playlist()
		if data == nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
		return
	case name == "init.mp4":
		w.Header().Set("Content-Type", "video/mp4")
	default:
		w.Header().Set("Content-Type", "video/iso.segment")
		if n, ok := play.HLSSegment(name); ok && !sess.live {
			sess.played.Store(int64(n))
			sess.prune(n)
		}
	}
	http.ServeFile(w, r, filepath.Join(sess.dir, name)) // name checked by play.HLSFile
}

// hlsStop: DELETE /api/hls/{sid} — the player closes, the connection is released right away.
func (s *Server) hlsStop(w http.ResponseWriter, r *http.Request) {
	if sess := s.hls.get(r.PathValue("sid")); sess != nil && sess.uid == userID(r) {
		sess.cancel()
	}
	w.WriteHeader(http.StatusNoContent)
}

// pipeResponse receives the response of the internal playback: the body goes to the HLS segmenter, an error is
// kept to be returned to the player.
type pipeResponse struct {
	header http.Header
	pw     *io.PipeWriter
	hold   func()    // waits while the conversion is far enough ahead of the player (movie), nil: never
	held   time.Time // last call to hold: at most once a second

	mu     sync.Mutex
	status int
	err    bytes.Buffer
	ready  chan struct{}
	once   sync.Once
}

func (p *pipeResponse) Header() http.Header { return p.header }

func (p *pipeResponse) WriteHeader(code int) {
	p.mu.Lock()
	if p.status == 0 {
		p.status = code
	}
	p.mu.Unlock()
	if code >= 400 {
		return // the error body follows; ready at the end of the internal playback
	}
	p.once.Do(func() { close(p.ready) })
}

func (p *pipeResponse) Write(b []byte) (int, error) {
	p.mu.Lock()
	if p.status == 0 {
		p.status = http.StatusOK
	}
	failed := p.status >= 400
	if failed && p.err.Len() < 4096 {
		p.err.Write(b)
	}
	p.mu.Unlock()
	if failed {
		return len(b), nil
	}
	p.once.Do(func() { close(p.ready) })
	if p.hold != nil && time.Since(p.held) >= time.Second {
		p.hold()
		p.held = time.Now()
	}
	return p.pw.Write(b)
}

func (p *pipeResponse) finish() { p.once.Do(func() { close(p.ready) }) }

func (p *pipeResponse) code() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status
}

func (p *pipeResponse) errBody() []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return bytes.Clone(p.err.Bytes())
}
