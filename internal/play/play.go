// Package play relaie la lecture d'un film depuis Dispatcharr : tel quel quand le navigateur sait lire le fichier,
// sinon remuxé en MP4 fragmenté par ffmpeg (vidéo recopiée, son converti en AAC).
package play

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"bingarr/internal/dispatcharr"
)

type Mode string

const (
	Direct Mode = "direct"
	Remux  Mode = "remux"
)

// Info décrit comment lire un titre.
type Info struct {
	Mode      Mode   `json:"mode"`
	Container string `json:"container"`
	Video     string `json:"video,omitempty"`
}

// ErrNoFFmpeg : le fichier demande une conversion mais ffmpeg est absent du serveur.
var ErrNoFFmpeg = errors.New("ce fichier doit être converti, mais ffmpeg n'est pas installé sur le serveur")

// directContainers sont lus nativement par les navigateurs (avec H.264/AAC, cas le plus courant chez les fournisseurs).
var directContainers = map[string]bool{"mp4": true, "m4v": true}

type Player struct {
	mu    sync.Mutex
	cache map[string]cachedInfo
	relay relay
}

type cachedInfo struct {
	info Info
	at   time.Time
}

// DirectContainer indique si le navigateur lit ce conteneur sans conversion.
func DirectContainer(ext string) bool { return directContainers[ext] }

func New() *Player { return &Player{cache: map[string]cachedInfo{}} }

// Probe détermine le mode de lecture d'un film à partir de l'extension connue de Dispatcharr (aucun appel au fournisseur).
func (p *Player) Probe(ctx context.Context, dc *dispatcharr.Client, uuid string, movieID int64) (Info, error) {
	p.mu.Lock()
	c, ok := p.cache[uuid]
	p.mu.Unlock()
	if ok && time.Since(c.at) < time.Hour {
		return c.info, nil
	}
	provs, err := dc.MovieProviders(ctx, movieID)
	if err != nil {
		return Info{}, err
	}
	ext := "mp4"
	if len(provs) > 0 {
		ext = provs[0].Extension
	}
	info := Info{Mode: Remux, Container: ext}
	if directContainers[ext] {
		info.Mode = Direct
	}
	p.mu.Lock()
	p.cache[uuid] = cachedInfo{info, time.Now()}
	p.mu.Unlock()
	return info, nil
}

// ServeDirect relaie le flux tel quel, avec l'en-tête Range pour l'avance rapide.
func ServeDirect(w http.ResponseWriter, r *http.Request, dc *dispatcharr.Client, uuid string) error {
	resp, err := dc.Open(r.Context(), "movie", uuid, r.Header.Get("Range"))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	if w.Header().Get("Accept-Ranges") == "" && resp.Header.Get("Content-Length") != "" {
		w.Header().Set("Accept-Ranges", "bytes")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	_, err = io.Copy(w, resp.Body)
	if errors.Is(err, context.Canceled) || r.Context().Err() != nil {
		return nil
	}
	return err
}

// RemuxArgs construit la commande ffmpeg : départ à start secondes, vidéo recopiée, son AAC stéréo, MP4 fragmenté sur la sortie standard.
// L'entrée est l'adresse du relais local (relay.go), qui accepte toujours les requêtes partielles (Range).
func RemuxArgs(input string, start float64) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin",
		"-reconnect", "1", "-reconnect_delay_max", "5", "-seekable", "1"}
	if start > 0 {
		args = append(args, "-ss", strconv.FormatFloat(start, 'f', 3, 64))
	}
	return append(args,
		"-i", input,
		"-map", "0:v:0", "-map", "0:a:0?",
		"-c:v", "copy",
		"-c:a", "aac", "-ac", "2", "-b:a", "192k",
		"-sn", "-dn",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4", "pipe:1")
}

// ServeRemux convertit le flux à la volée. ffmpeg s'arrête avec la requête, ce qui libère la connexion Dispatcharr.
func (p *Player) ServeRemux(w http.ResponseWriter, r *http.Request, dc *dispatcharr.Client, uuid string, start float64) error {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return ErrNoFFmpeg
	}
	input, done, err := p.relay.register(dc, uuid)
	if err != nil {
		return err
	}
	defer done()
	cmd := exec.CommandContext(r.Context(), bin, RemuxArgs(input, start)...)
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{buf: &stderr, max: 4096}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store")
	began := time.Now()
	fw := &flushWriter{w: w, rc: http.NewResponseController(w)}
	fw.first = func() {
		slog.Info("remux démarré", "start", start, "attente", time.Since(began).Round(100*time.Millisecond))
	}
	n, copyErr := io.Copy(fw, out)
	waitErr := cmd.Wait()
	slog.Info("remux terminé", "start", start, "durée", time.Since(began).Round(time.Second), "octets", n)
	if r.Context().Err() != nil {
		return nil
	}
	if waitErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "429") || strings.Contains(msg, "503") {
			return dispatcharr.ErrBusy
		}
		slog.Warn("ffmpeg", "err", waitErr, "stderr", msg)
		return fmt.Errorf("conversion interrompue : %w", waitErr)
	}
	return copyErr
}

type flushWriter struct {
	w     io.Writer
	rc    *http.ResponseController
	first func() // appelé au premier envoi (journal du délai de démarrage)
}

func (f *flushWriter) Write(p []byte) (int, error) {
	if f.first != nil {
		f.first()
		f.first = nil
	}
	n, err := f.w.Write(p)
	_ = f.rc.Flush()
	return n, err
}

type limitedWriter struct {
	buf *bytes.Buffer
	max int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if room := l.max - l.buf.Len(); room > 0 {
		if len(p) > room {
			l.buf.Write(p[:room])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}
