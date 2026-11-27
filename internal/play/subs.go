package play

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"kinoria/internal/source"
)

// Sous-titres texte : pendant une conversion, ffmpeg écrit aussi chaque piste de sous-titres texte du fichier en WebVTT
// dans un fichier temporaire (une seule lecture du flux, donc aucune connexion supplémentaire chez le fournisseur).
// Le lecteur lit les répliques au fur et à mesure (Cues). Les sous-titres en image (PGS, DVD) ne sont pas convertibles
// en texte : ils sont ignorés.

// textCodecs : codecs de sous-titres que ffmpeg sait convertir en WebVTT.
var textCodecs = map[string]bool{"subrip": true, "srt": true, "ass": true, "ssa": true, "mov_text": true, "webvtt": true, "text": true}

// TextSubtitle indique qu'une piste est un sous-titre texte, donc proposable dans le lecteur.
func TextSubtitle(t Track) bool { return t.Kind == "subtitle" && textCodecs[strings.ToLower(t.Codec)] }

// subsKeep : durée de conservation des répliques après la fin d'une conversion (le lecteur a pu prendre de l'avance).
const subsKeep = 10 * time.Minute

var sidPattern = regexp.MustCompile(`^[a-z0-9]{8,40}$`)

// ValidSID contrôle l'identifiant de session de sous-titres choisi par le lecteur.
func ValidSID(sid string) bool { return sidPattern.MatchString(sid) }

type subSession struct {
	owner string         // compte et titre qui ont lancé la conversion
	files map[int]string // index de piste de sous-titres → fichier WebVTT
	ended time.Time      // fin de la conversion (zéro tant qu'elle tourne)
}

type subStore struct {
	mu   sync.Mutex
	root string
	m    map[string]*subSession
}

// begin prépare l'extraction des sous-titres texte connus d'un fichier pour la session sid et renvoie les sorties
// ffmpeg à ajouter, plus la fonction à appeler en fin de conversion. Rien si les pistes ne sont pas encore connues.
func (p *Player) beginSubs(t source.Ref, sid, owner string) ([]string, func()) {
	if sid == "" || !ValidSID(sid) {
		return nil, func() {}
	}
	var idx []int
	for _, tr := range p.Tracks(t) {
		if TextSubtitle(tr) {
			idx = append(idx, tr.Index)
		}
	}
	if len(idx) == 0 {
		return nil, func() {}
	}
	s := &p.subs
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanLocked()
	if s.root == "" {
		s.root = filepath.Join(os.TempDir(), "kinoria-subs")
		// Fichiers laissés par un précédent démarrage du serveur.
		if old, err := filepath.Glob(filepath.Join(s.root, "*.vtt")); err == nil {
			for _, f := range old {
				_ = os.Remove(f)
			}
		}
	}
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		return nil, func() {}
	}
	if s.m == nil {
		s.m = map[string]*subSession{}
	}
	if old, ok := s.m[sid]; ok && old.owner != owner {
		return nil, func() {} // identifiant déjà pris par un autre compte
	}
	sess := &subSession{owner: owner, files: map[int]string{}}
	var args []string
	for _, i := range idx {
		f := filepath.Join(s.root, sid+"-"+strconv.Itoa(i)+".vtt")
		sess.files[i] = f
		args = append(args, "-map", "0:s:"+strconv.Itoa(i), "-c:s", "webvtt", "-flush_packets", "1", "-f", "webvtt", "-y", f)
	}
	s.m[sid] = sess
	return args, func() {
		s.mu.Lock()
		sess.ended = time.Now()
		s.mu.Unlock()
	}
}

// cleanLocked supprime les sessions terminées depuis plus de subsKeep.
func (s *subStore) cleanLocked() {
	for sid, sess := range s.m {
		if !sess.ended.IsZero() && time.Since(sess.ended) > subsKeep {
			for _, f := range sess.files {
				_ = os.Remove(f)
			}
			delete(s.m, sid)
		}
	}
}

// Cue est une réplique, en secondes depuis le début du flux converti.
type Cue struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Text  string  `json:"text"`
}

// Cues renvoie les répliques de la piste track écrites depuis la n-ième (from), et si la conversion est terminée.
// ok est faux si la session est inconnue, d'un autre compte, ou ne contient pas cette piste.
func (p *Player) Cues(sid, owner string, track, from int) (cues []Cue, ended, ok bool) {
	s := &p.subs
	s.mu.Lock()
	sess := s.m[sid]
	var file string
	if sess != nil && sess.owner == owner {
		file, ok = sess.files[track]
		ended = !sess.ended.IsZero()
	}
	s.mu.Unlock()
	if !ok {
		return nil, false, false
	}
	data, err := os.ReadFile(file) // #nosec G304 -- chemin fixé par beginSubs (dossier temporaire + identifiant validé)
	if err != nil {
		return []Cue{}, ended, true // fichier pas encore créé
	}
	all, _ := parseVTT(data)
	if !ended && len(all) > 0 && data[len(data)-1] != '\n' {
		all = all[:len(all)-1] // dernière réplique en cours d'écriture (ffmpeg écrit chaque réplique d'un bloc)
	}
	if from < 0 || from > len(all) {
		from = len(all)
	}
	return all[from:], ended, true
}

var cueTiming = regexp.MustCompile(`^((?:\d+:)?\d{1,2}:\d{2}[.,]\d{3})\s+-->\s+((?:\d+:)?\d{1,2}:\d{2}[.,]\d{3})`)

// parseVTT lit les répliques d'un fichier WebVTT (texte brut, balises de style conservées telles quelles).
func parseVTT(data []byte) ([]Cue, error) {
	out := []Cue{}
	var cur *Cue
	var text []string
	flush := func() {
		if cur != nil && len(text) > 0 {
			cur.Text = strings.Join(text, "\n")
			out = append(out, *cur)
		}
		cur, text = nil, nil
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if m := cueTiming.FindStringSubmatch(line); m != nil {
			flush()
			cur = &Cue{Start: vttTime(m[1]), End: vttTime(m[2])}
			continue
		}
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		if cur != nil {
			text = append(text, line)
		}
	}
	flush()
	return out, sc.Err()
}

// vttTime convertit « hh:mm:ss.mmm » ou « mm:ss.mmm » en secondes.
func vttTime(v string) float64 {
	v = strings.ReplaceAll(v, ",", ".")
	parts := strings.Split(v, ":")
	total := 0.0
	for _, p := range parts {
		n, _ := strconv.ParseFloat(p, 64)
		total = total*60 + n
	}
	return total
}
