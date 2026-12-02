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
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"kinoria/internal/play"
)

// Lecture HLS pour Safari et l'application iOS (voir play/hls.go). Une demande de flux avec ?hls=1 ouvre une session :
// la lecture habituelle (connexion partagée, suivi d'activité, conversion, sous-titres) est lancée en interne et son
// MP4 fragmenté est découpé en segments, servis par /api/hls/{sid}/{fichier}. La session s'arrête quand le lecteur se
// ferme (DELETE), quand il ne demande plus rien, ou à la fin du flux.

const (
	hlsIdleVOD  = 5 * time.Minute  // film en pause : la session (et la connexion) reste ouverte un moment
	hlsIdleLive = 45 * time.Second // TV en direct : le lecteur recharge la liste toutes les quelques secondes
	hlsKeep     = 20               // segments gardés derrière le dernier demandé (film)
	hlsStartMax = 45 * time.Second // délai maximal pour le premier segment
)

type hlsSession struct {
	id, key string
	uid     int64
	dir     string
	live    bool
	cancel  context.CancelFunc
	done    chan struct{}
	last    atomic.Int64 // dernière demande du lecteur (Unix nano)

	mu       sync.Mutex
	pruned   int    // segments supprimés jusqu'à ce numéro (exclu)
	lastList []byte // dernière liste de lecture complète
}

func (s *hlsSession) touch() { s.last.Store(time.Now().UnixNano()) }

// playlist lit la liste de lecture. ffmpeg la réécrit sur place à chaque segment : une lecture qui tombe pendant
// l'écriture donne une liste tronquée, remplacée alors par la dernière version complète.
func (s *hlsSession) playlist() []byte {
	data, err := os.ReadFile(filepath.Join(s.dir, play.HLSMedia)) // #nosec G304 -- dossier temporaire de la session
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil && bytes.HasPrefix(data, []byte("#EXTM3U\n")) && bytes.HasSuffix(data, []byte("\n")) && bytes.Contains(data, []byte("#EXTINF")) {
		if !s.live {
			// Film : la liste grandit au fil de la conversion (sans fin annoncée) ; sans cette indication, le lecteur
			// partirait près de sa fin comme pour un direct, et rattraperait la conversion.
			data = bytes.Replace(data, []byte("#EXTM3U\n"), []byte("#EXTM3U\n#EXT-X-START:TIME-OFFSET=0,PRECISE=YES\n"), 1)
		}
		s.lastList = data
	}
	return s.lastList
}

func (s *hlsSession) idle() time.Duration { return time.Since(time.Unix(0, s.last.Load())) }

// prune supprime les segments déjà lus d'un film (le lecteur ne revient pas en arrière : un saut ouvre une nouvelle session).
func (s *hlsSession) prune(current int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ; s.pruned < current-hlsKeep; s.pruned++ {
		_ = os.Remove(filepath.Join(s.dir, segName(s.pruned)))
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

// stopKey arrête la session précédente du même lecteur (saut, changement de piste) et attend qu'elle ait libéré
// sa connexion avant d'en ouvrir une autre.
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

// reap arrête les sessions abandonnées (lecteur fermé sans prévenir) et nettoie les dossiers d'un démarrage précédent.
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

// hlsable ajoute la lecture HLS (?hls=1) à une route de flux.
func (s *Server) hlsable(h http.HandlerFunc, live bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("hls") != "1" {
			h(w, r)
			return
		}
		s.hlsStart(w, r, h, live)
	}
}

// hlsStart ouvre une session et répond {url, id} dès que le premier segment est prêt, ou l'erreur de la lecture.
func (s *Server) hlsStart(w http.ResponseWriter, r *http.Request, h http.HandlerFunc, live bool) {
	m := &s.hls
	m.startReaper()
	uid := userID(r)
	key := strconv.FormatInt(uid, 10) + "|" + r.URL.Path
	m.stopKey(key)

	dir, err := os.MkdirTemp("", "kinoria-hls-")
	if err != nil {
		fail(w, err)
		return
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	// La session dure au-delà de cette requête : contexte détaché (le compte connecté reste dans ses valeurs).
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	sess := &hlsSession{id: hex.EncodeToString(b), key: key, uid: uid, dir: dir, live: live, cancel: cancel, done: make(chan struct{})}
	sess.touch()
	m.mu.Lock()
	if m.sessions == nil {
		m.sessions = map[string]*hlsSession{}
	}
	m.sessions[sess.id] = sess
	m.mu.Unlock()
	slog.Info("hls : session ouverte", "id", sess.id[:8], "flux", r.URL.Path) // sans la requête : un jeton de lecture (?t=) n'a rien à faire dans les journaux

	in := r.Clone(ctx)
	q := in.URL.Query()
	q.Del("hls")
	if !live {
		q.Set("hlsaudio", "1") // son d'origine gardé quand Safari et iOS le lisent (voir appleAudio)
	} else {
		q.Del("hlsaudio")
	}
	in.URL.RawQuery = q.Encode()
	in.RequestURI = in.URL.RequestURI()
	in.Header.Del("Range")
	in.Header.Del("Accept-Encoding")

	segDone := make(chan struct{}) // découpage terminé (fin du flux ou erreur)
	var segErr error               // erreur du découpage, lisible après segDone
	pr, pw := io.Pipe()
	rw := &pipeResponse{header: http.Header{}, pw: pw, ready: make(chan struct{})}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		h(rw, in)
		rw.finish()
		_ = pw.Close()
	}()
	go func() {
		defer wg.Done()
		// Débit du fichier annoncé par la lecture interne (en-tête écrit avant les premiers octets lus ici).
		bitrate := func() int {
			n, _ := strconv.Atoi(rw.header.Get("Kinoria-Bitrate"))
			return n * 1000
		}
		if err := play.Segment(ctx, pr, dir, live, bitrate); err != nil {
			slog.Warn("hls", "err", err)
			segErr = err
		}
		close(segDone)
		_ = pr.Close() // découpage arrêté : la lecture interne échoue à l'écriture et libère sa connexion
	}()
	go func() {
		// Flux entièrement découpé : les segments restent servis jusqu'à la fermeture du lecteur (DELETE) ou
		// son inactivité ; la connexion du fournisseur, elle, est déjà libérée.
		wg.Wait()
		<-ctx.Done()
		m.mu.Lock()
		delete(m.sessions, sess.id)
		m.mu.Unlock()
		_ = os.RemoveAll(dir)
		slog.Info("hls : session fermée", "id", sess.id[:8])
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
	// Premier segment : la liste est lisible dès qu'elle en décrit un.
	deadline := time.Now().Add(hlsStartMax)
	for {
		if data, err := os.ReadFile(filepath.Join(dir, play.HLSMedia)); err == nil && bytes.Contains(data, []byte("#EXTINF")) { // #nosec G304 -- dossier temporaire de la session
			break
		}
		select {
		case <-segDone:
			if data, err := os.ReadFile(filepath.Join(dir, play.HLSMedia)); err == nil && bytes.Contains(data, []byte("#EXTINF")) { // #nosec G304 -- dossier temporaire de la session
				continue
			}
			cancel()
			msg := "La conversion s'est arrêtée avant le premier segment."
			if b := rw.errBody(); len(b) > 0 {
				msg = string(b)
			} else if segErr != nil && isAdmin(r) {
				// Détail technique pour l'administrateur (message de ffmpeg, sans adresse : l'entrée est un tube).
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
	// audio : traitement du son (aac, copy, surround), pour le libellé du lecteur ; vide pour la TV en direct.
	writeJSON(w, map[string]string{"id": sess.id, "url": "/api/hls/" + sess.id + "/" + play.HLSPlaylist, "audio": rw.header.Get("Kinoria-Audio")})
}

// hlsFile : GET /api/hls/{sid}/{file} — liste de lecture et segments d'une session. Sans cookie exigé (lecteur
// vidéo d'iOS) : l'identifiant de session, impossible à deviner, suffit ; un autre compte connecté n'y a pas accès.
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
		// Vidéo HEVC : la liste maître (codec, HDR) d'abord ; le lecteur demande ensuite la liste des segments.
		if name == play.HLSPlaylist {
			if master, err := os.ReadFile(filepath.Join(sess.dir, play.HLSMaster)); err == nil { // #nosec G304 -- dossier temporaire de la session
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
			sess.prune(n)
		}
	}
	http.ServeFile(w, r, filepath.Join(sess.dir, name)) // nom vérifié par play.HLSFile
}

// hlsStop : DELETE /api/hls/{sid} — le lecteur se ferme, la connexion se libère tout de suite.
func (s *Server) hlsStop(w http.ResponseWriter, r *http.Request) {
	if sess := s.hls.get(r.PathValue("sid")); sess != nil && sess.uid == userID(r) {
		sess.cancel()
	}
	w.WriteHeader(http.StatusNoContent)
}

// pipeResponse reçoit la réponse de la lecture interne : le corps part vers le découpage HLS, une erreur est gardée
// pour être renvoyée au lecteur.
type pipeResponse struct {
	header http.Header
	pw     *io.PipeWriter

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
		return // le corps de l'erreur suit ; ready à la fin de la lecture interne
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
