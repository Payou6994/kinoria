// Package play relaie la lecture d'un film depuis la source : tel quel quand le navigateur sait lire le fichier,
// sinon remuxé en MP4 fragmenté par ffmpeg (vidéo recopiée, son converti en AAC).
package play

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"kinoria/internal/source"
)

type Mode string

const (
	Direct    Mode = "direct"
	Remux     Mode = "remux"
	Transcode Mode = "transcode" // HEVC → H.264 par le GPU, pour les navigateurs qui ne lisent pas le HEVC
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
	mu     sync.Mutex
	cache  map[string]cachedInfo
	relay  relay
	tracks trackCache
	subs   subStore
	hub    Hub // diffusions de TV en direct (une connexion par chaîne, partagée)

	noTonemap sync.Map // fichiers dont le HDR n'a pas pu être converti par le GPU (clé : trackKey)

	// OnFile, s'il est défini, reçoit la description du fichier faite par ffmpeg au démarrage d'une conversion
	// (appelé à part, une fois par conversion) : de quoi corriger la fiche technique de la version lue.
	OnFile func(t source.Ref, f FileInfo)
}

type cachedInfo struct {
	info Info
	at   time.Time
}

// DirectContainer indique si le navigateur lit ce conteneur sans conversion.
func DirectContainer(ext string) bool { return directContainers[ext] }

func New() *Player { return &Player{cache: map[string]cachedInfo{}} }

// Probe détermine le mode de lecture d'un film à partir de l'extension connue de la source (aucun appel au fournisseur).
func (p *Player) Probe(ctx context.Context, src source.Source, uuid string, movieID int64) (Info, error) {
	p.mu.Lock()
	c, ok := p.cache[uuid]
	p.mu.Unlock()
	if ok && time.Since(c.at) < time.Hour {
		return c.info, nil
	}
	provs, err := src.Versions(ctx, movieID)
	if err != nil {
		return Info{}, err
	}
	ext := "mp4"
	if len(provs) > 0 {
		ext = provs[0].Container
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

// RemuxArgs construit la commande ffmpeg : départ à start secondes, vidéo recopiée, son selon out (AAC stéréo par
// défaut), MP4 fragmenté sur la sortie standard.
// L'entrée est l'adresse du relais local (relay.go), qui accepte toujours les requêtes partielles (Range).
// audio est l'index de la piste audio voulue (0 : la première). Le niveau de journal « info » fait décrire
// les pistes du fichier au démarrage (voir tracks.go), sans barre de progression (-nostats).
func RemuxArgs(input string, start float64, audio int, out AudioOut) []string {
	args := []string{"-hide_banner", "-loglevel", "info", "-nostats", "-nostdin",
		"-reconnect", "1", "-reconnect_delay_max", "5", "-seekable", seekable(start)}
	if start > 0 {
		args = append(args, "-ss", strconv.FormatFloat(start, 'f', 3, 64))
	}
	args = append(args,
		"-i", input,
		"-map", "0:v:0", "-map", audioMap(audio),
		"-c:v", "copy")
	args = append(args, out.args()...)
	return append(args,
		"-sn", "-dn", "-map_chapters", "-1", // chapitres du MKV : en MP4, une piste texte de plus
		"-movflags", out.movflags(),
		"-f", "mp4", "pipe:1")
}

// TranscodeOpts décrit la vidéo source pour le transcodage (fiche technique du film).
type TranscodeOpts struct {
	Width, Height int
	HDR           bool     // source HDR (HDR10, HLG…) : conversion en SDR
	Tonemap       bool     // tone mapping matériel (tonemap_vaapi) ; sinon simple passage en 8 bits
	Audio         int      // index de la piste audio (0 : la première)
	AudioOut      AudioOut // traitement du son (AAC stéréo par défaut)
	FPS           float64  // images par seconde du film (0 : inconnues), pour une image clé toutes les 2 s
}

// rates : débit visé, débit maximal et tampon de l'encodeur H.264 selon la hauteur de l'image. Généreux : la
// conversion sert un navigateur sur le réseau de la maison, et le H.264 a besoin de débit pour garder le grain d'un
// film 4K ramené en 1080p ; le maximum laisse de la marge aux scènes chargées, le tampon couvre deux secondes.
func rates(h int) (target, peak, buf string) {
	switch {
	case h > 0 && h <= 576:
		return "3M", "4500k", "9M"
	case h > 0 && h <= 720:
		return "6M", "9M", "18M"
	}
	return "12M", "18M", "36M"
}

// gop : une image clé toutes les deux secondes, d'après la cadence du film (48 images si elle est inconnue).
func gop(fps float64) string {
	if fps <= 0 {
		return "48"
	}
	return strconv.Itoa(int(fps*2 + 0.5))
}

// AudioOut est le traitement du son d'une conversion.
type AudioOut int

const (
	// AudioAAC : AAC stéréo, lu par tous les navigateurs (défaut).
	AudioAAC AudioOut = iota
	// AudioCopy : piste recopiée telle quelle (AC3, E-AC3 et son Atmos : lus par Safari et iOS).
	AudioCopy
	// AudioSurround : E-AC3 5.1 (son multicanal que Safari et iOS ne lisent pas tel quel : DTS, TrueHD…).
	AudioSurround
	// AudioAAC51 : AAC 5.1, lu par tous les navigateurs (Chrome, Firefox) quand le son d'origine est multicanal.
	AudioAAC51
)

// String nomme le traitement du son (en-tête Kinoria-Audio, libellé du lecteur) : aac, copy ou surround.
func (a AudioOut) String() string {
	switch a {
	case AudioCopy:
		return "copy"
	case AudioSurround:
		return "surround"
	case AudioAAC51:
		return "aac51"
	}
	return "aac"
}

// movflags : MP4 fragmenté lisible au fil de l'eau. Son recopié (AC3, E-AC3) : en-tête écrit après le premier
// fragment (delay_moov), ffmpeg devant lire les premières trames pour décrire la piste.
func (a AudioOut) movflags() string {
	if a == AudioCopy {
		return "frag_keyframe+empty_moov+delay_moov+default_base_moof"
	}
	return "frag_keyframe+empty_moov+default_base_moof"
}

func (a AudioOut) args() []string {
	switch a {
	case AudioCopy:
		return []string{"-c:a", "copy"}
	case AudioSurround:
		return []string{"-c:a", "eac3", "-ac", "6", "-b:a", "640k"}
	case AudioAAC51:
		return []string{"-c:a", "aac", "-ac", "6", "-b:a", "448k"}
	}
	return []string{"-c:a", "aac", "-ac", "2", "-b:a", "192k"}
}

// audioMap sélectionne la piste audio voulue ; « ? » : pas d'erreur pour un fichier sans son.
func audioMap(audio int) string {
	return "0:a:" + itoa(max(audio, 0)) + "?"
}

// target réduit la définition à 1080p au plus, en gardant les proportions et des dimensions paires.
func (o TranscodeOpts) target() (int, int) {
	w, h := o.Width, o.Height
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	if w > 1920 || h > 1080 {
		if w*1080 > h*1920 {
			w, h = 1920, h*1920/w
		} else {
			w, h = w*1080/h, 1080
		}
	}
	return w &^ 1, h &^ 1
}

// TranscodeArgs construit la commande ffmpeg de transcodage matériel (VAAPI) : décodage HEVC par le GPU,
// passage en SDR 8 bits, réduction à 1080p au plus, encodage H.264, son AAC stéréo, MP4 fragmenté.
func TranscodeArgs(input, device string, start float64, o TranscodeOpts) []string {
	args := []string{"-hide_banner", "-loglevel", "info", "-nostats", "-nostdin",
		"-hwaccel", "vaapi", "-hwaccel_device", device, "-hwaccel_output_format", "vaapi",
		"-reconnect", "1", "-reconnect_delay_max", "5", "-seekable", seekable(start)}
	if start > 0 {
		args = append(args, "-ss", strconv.FormatFloat(start, 'f', 3, 64))
	}
	var filters []string
	if o.HDR && o.Tonemap {
		filters = append(filters, "tonemap_vaapi=format=nv12:t=bt709:m=bt709:p=bt709")
	}
	scale := "scale_vaapi=format=nv12"
	w, h := o.target()
	if w > 0 && (w != o.Width || h != o.Height) {
		scale = fmt.Sprintf("scale_vaapi=w=%d:h=%d:format=nv12", w, h)
	}
	filters = append(filters, scale)
	rate, peak, buf := rates(h)
	args = append(args,
		"-i", input,
		"-map", "0:v:0", "-map", audioMap(o.Audio),
		"-vf", strings.Join(filters, ","),
		"-c:v", "h264_vaapi", "-profile:v", "high", "-b:v", rate, "-maxrate", peak, "-bufsize", buf, "-g", gop(o.FPS))
	if o.HDR && o.Tonemap {
		// Image ramenée en BT.709 par tonemap_vaapi : on l'écrit dans le flux H.264 (VUI) par un filtre de flux. Les
		// options -colorspace / -color_primaries / -color_trc feraient insérer par ffmpeg une conversion de couleurs
		// logicielle avant l'encodeur, impossible avec des images restées sur le GPU (« Function not implemented »).
		args = append(args, "-bsf:v", "h264_metadata=colour_primaries=1:transfer_characteristics=1:matrix_coefficients=1")
	}
	args = append(args, o.AudioOut.args()...)
	return append(args,
		"-sn", "-dn", "-map_chapters", "-1", // chapitres du MKV : en MP4, une piste texte de plus
		"-movflags", o.AudioOut.movflags(),
		"-f", "mp4", "pipe:1")
}

// Subs demande l'extraction des sous-titres texte pendant une conversion : SID identifie la session (choisie par le
// lecteur), Owner le compte et le titre, seuls autorisés à en lire les répliques. SID vide : pas d'extraction.
type Subs struct{ SID, Owner string }

// ServeRemux convertit le flux à la volée (vidéo recopiée). ffmpeg s'arrête avec la requête, ce qui libère la connexion chez le fournisseur.
func (p *Player) ServeRemux(w http.ResponseWriter, r *http.Request, src source.Source, t source.Ref, start float64, audio int, out AudioOut, subs Subs) error {
	input, done, err := p.relay.register(src, t)
	if err != nil {
		return err
	}
	defer done()
	extra, end := p.beginSubs(t, subs.SID, subs.Owner)
	defer end()
	_, err = runFFmpeg(w, r, "remux", start, append(RemuxArgs(input, start, audio, out), extra...), p.remember(t))
	return err
}

// remember enregistre les pistes que ffmpeg décrit au démarrage d'une conversion.
func (p *Player) remember(t source.Ref) func(string) {
	return func(head string) {
		f := parseFile(head)
		if len(f.Tracks) > 0 || f.Duration > 0 {
			p.tracks.set(trackKey(t), f.Tracks, f.Duration)
		}
		if p.OnFile != nil && f.VideoCodec != "" {
			go p.OnFile(t, f)
		}
	}
}

// ServeTranscode transcode le flux en H.264 avec le GPU. Si le tone mapping matériel échoue avant la première image,
// on recommence sans (couleurs moins justes, mais lecture possible).
func (p *Player) ServeTranscode(w http.ResponseWriter, r *http.Request, src source.Source, t source.Ref, device string, start float64, o TranscodeOpts, subs Subs) error {
	input, done, err := p.relay.register(src, t)
	if err != nil {
		return err
	}
	defer done()
	extra, end := p.beginSubs(t, subs.SID, subs.Owner)
	defer end()
	o.Tonemap = o.HDR
	wrote, err := runFFmpeg(w, r, "transcodage", start, append(TranscodeArgs(input, device, start, o), extra...), p.remember(t))
	if err != nil && !wrote && o.Tonemap && r.Context().Err() == nil && !errors.Is(err, source.ErrBusy) {
		slog.Warn("transcodage : nouvel essai sans tone mapping", "err", err)
		o.Tonemap = false
		_, err = runFFmpeg(w, r, "transcodage", start, append(TranscodeArgs(input, device, start, o), extra...), p.remember(t))
		if err == nil {
			p.noTonemap.Store(trackKey(t), true) // HDR passé sans conversion : couleurs délavées, signalées au lecteur
		}
	}
	return err
}

// TonemapFailed indique que le GPU n'a pas su convertir le HDR de ce fichier en SDR lors d'une conversion
// précédente : l'image transcodée est lue avec des couleurs délavées.
func (p *Player) TonemapFailed(t source.Ref) bool {
	_, ok := p.noTonemap.Load(trackKey(t))
	return ok
}

// runFFmpeg lance ffmpeg et envoie sa sortie au navigateur. wrote indique si des octets ont déjà été envoyés
// (après quoi un nouvel essai n'est plus possible).
func runFFmpeg(w http.ResponseWriter, r *http.Request, label string, start float64, args []string, onHead func(string)) (wrote bool, err error) {
	return runFFmpegInput(w, r, label, start, args, onHead, nil)
}

// runFFmpegInput : comme runFFmpeg, avec une entrée lue par ffmpeg sur pipe:0 (TV en direct partagée).
func runFFmpegInput(w http.ResponseWriter, r *http.Request, label string, start float64, args []string, onHead func(string), stdin io.Reader) (wrote bool, err error) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return false, ErrNoFFmpeg
	}
	// Arguments construits par Kinoria (RemuxArgs, TranscodeArgs), sans shell ; l'entrée est l'adresse du relais local.
	cmd := exec.CommandContext(r.Context(), bin, args...) // #nosec G204 -- ffmpeg trouvé dans le PATH, arguments internes
	stderr := &stderrCapture{onHead: onHead}
	cmd.Stderr = stderr
	cmd.Stdin = stdin
	// Fin de ffmpeg : ne pas attendre indéfiniment la copie de l'entrée (flux en direct bloqué chez le fournisseur).
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return false, err
	}
	if err := cmd.Start(); err != nil {
		return false, err
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store")
	began := time.Now()
	fw := &flushWriter{w: w, rc: http.NewResponseController(w)}
	fw.first = func() {
		slog.Info(label+" démarré", "start", start, "attente", time.Since(began).Round(100*time.Millisecond))
	}
	n, copyErr := io.Copy(fw, out)
	waitErr := cmd.Wait()
	slog.Info(label+" terminé", "start", start, "durée", time.Since(began).Round(time.Second), "octets", n)
	if r.Context().Err() != nil {
		return n > 0, nil
	}
	if waitErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if busyReply.MatchString(msg) {
			return n > 0, source.ErrBusy
		}
		slog.Warn("ffmpeg", "étape", label, "err", waitErr, "stderr", msg, "gpu", strings.Join(stderr.gpu, " | "))
		reason := ffmpegReason(msg)
		if len(stderr.gpu) > 0 {
			// La cause d'un repli du GPU en décodage logiciel est plus haut dans la sortie : elle passe en premier.
			reason = strings.Join(stderr.gpu, " · ") + " · " + reason
		}
		return n > 0, &FFmpegError{Err: waitErr, Reason: reason}
	}
	return n > 0, copyErr
}

// busyReply reconnaît un refus du relais local (fournisseur saturé) dans la sortie de ffmpeg : « HTTP error 503 »,
// « Server returned 429 … ». Pas un simple « 503 » : il se trouve aussi dans les adresses mémoire et les tailles.
var busyReply = regexp.MustCompile(`(?i)(HTTP error|Server returned) (429|503)\b`)

// FFmpegError : ffmpeg s'est arrêté en erreur. Reason résume sa cause (dernières lignes d'erreur), montrée aux
// administrateurs à la place de « erreur interne ».
type FFmpegError struct {
	Err    error
	Reason string
}

func (e *FFmpegError) Error() string { return "conversion interrompue : " + e.Err.Error() }
func (e *FFmpegError) Unwrap() error { return e.Err }

// ffmpegReason garde, de la sortie d'erreur de ffmpeg, les trois premières lignes qui disent pourquoi (erreur, échec,
// fonction absente), sans les listes de formats, les lignes de fin génériques ni l'adresse du relais.
func ffmpegReason(stderr string) string {
	var keep []string
	for _, l := range strings.Split(stderr, "\n") {
		l = strings.TrimSpace(l)
		low := strings.ToLower(l)
		if l == "" || len(l) >= 200 || strings.Contains(l, "http://") || strings.Contains(low, "terminating thread") || strings.Contains(low, "conversion failed") {
			continue
		}
		if strings.Contains(low, "error") || strings.Contains(low, "failed") || strings.Contains(low, "not implemented") || strings.Contains(low, "invalid") {
			// Sans l'adresse mémoire de ffmpeg (« [vf#0:0 @ 0x7f31…] ») : illisible et changeante.
			if i := strings.Index(l, "] "); strings.HasPrefix(l, "[") && i > 0 {
				l = l[i+2:]
			}
			keep = append(keep, l)
		}
		if len(keep) == 3 {
			break
		}
	}
	return strings.Join(keep, " · ")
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

// seekable : au début du film, lecture dans l'ordre (ffmpeg ne va pas chercher l'index en fin de fichier MKV, le
// démarrage est plus rapide) ; pour une reprise en cours de film, sauts directs par requêtes partielles (Range).
func seekable(start float64) string {
	if start > 0 {
		return "1"
	}
	return "0"
}
