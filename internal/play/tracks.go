package play

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"kinoria/internal/source"
)

// Track décrit une piste audio ou de sous-titres d'un fichier, telle que ffmpeg l'annonce au démarrage.
// Index est la position parmi les pistes du même type (0 : première piste audio), utilisée par « -map 0:a:N ».
type Track struct {
	Kind     string `json:"kind"` // « audio » ou « subtitle »
	Index    int    `json:"index"`
	Lang     string `json:"lang,omitempty"` // code ISO 639-2 (fre, eng…) tel que déclaré dans le fichier
	Codec    string `json:"codec,omitempty"`
	Channels string `json:"channels,omitempty"` // « 5.1(side) », « stereo »…
	Profile  string `json:"profile,omitempty"`  // « DTS-HD MA », « Dolby TrueHD + Dolby Atmos »…
	Title    string `json:"title,omitempty"`
	Default  bool   `json:"default,omitempty"`
	Forced   bool   `json:"forced,omitempty"`
}

var streamLine = regexp.MustCompile(`^\s*Stream #0:\d+(?:\[[^\]]*\])?(?:\(([a-zA-Z]{2,3})\))?(?:\[[^\]]*\])?: (Audio|Subtitle): ([^,\s]+)(.*)$`)

// parseTracks lit la description des entrées que ffmpeg écrit au démarrage (niveau de journal « info »).
func parseTracks(stderr string) []Track {
	var out []Track
	counts := map[string]int{}
	var last *Track
	inInput := false
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "Input #"):
			inInput = true
			continue
		case strings.HasPrefix(line, "Output #"), strings.HasPrefix(line, "Stream mapping:"):
			return out
		}
		if !inInput {
			continue
		}
		if m := streamLine.FindStringSubmatch(line); m != nil {
			kind := strings.ToLower(m[2])
			t := Track{Kind: kind, Index: counts[kind], Lang: strings.ToLower(m[1]), Codec: m[3]}
			counts[kind]++
			rest := m[4]
			t.Default = strings.Contains(rest, "(default)")
			t.Forced = strings.Contains(rest, "(forced)")
			if kind == "audio" {
				// « (DTS-HD MA), 48000 Hz, 7.1, s32p (24 bit) » : le profil suit le codec entre parenthèses.
				if p, ok := strings.CutPrefix(rest, " ("); ok {
					if end := strings.Index(p, ")"); end > 0 && !strings.Contains(p[:end], " / ") {
						t.Profile = p[:end]
					}
				}
				// « , 48000 Hz, 5.1(side), fltp, 640 kb/s »
				parts := strings.Split(rest, ",")
				if len(parts) > 2 {
					t.Channels = strings.TrimSpace(parts[2])
				}
			}
			if t.Lang == "und" {
				t.Lang = ""
			}
			out = append(out, t)
			last = &out[len(out)-1]
			continue
		}
		if strings.Contains(line, "Stream #") {
			last = nil // autre type de piste (vidéo, données…)
			continue
		}
		if last != nil {
			if k, v, ok := strings.Cut(strings.TrimSpace(line), ":"); ok && strings.TrimSpace(k) == "title" && last.Title == "" {
				last.Title = strings.TrimSpace(v)
			}
		}
	}
	return out
}

// stderrCapture garde le début de la sortie d'erreur de ffmpeg jusqu'à la description des entrées (pour en tirer les pistes),
// puis seulement les derniers kilo-octets (pour expliquer une erreur).
type stderrCapture struct {
	head   bytes.Buffer
	tail   []byte
	done   bool
	onHead func(string)
	gpu    []string // lignes sur le décodage ou l'encodage par le GPU (hwaccel, VAAPI), où qu'elles soient
}

// gpuLine reconnaît une ligne de ffmpeg sur l'accélération matérielle (raison d'un repli en décodage logiciel).
func gpuLine(l string) bool {
	low := strings.ToLower(l)
	return strings.Contains(low, "hwaccel") || strings.Contains(low, "libva") || strings.Contains(low, "vaapi") && (strings.Contains(low, "fail") || strings.Contains(low, "error") || strings.Contains(low, "not supported") || strings.Contains(low, "unsupported"))
}

const (
	maxHead = 64 << 10
	maxTail = 4 << 10
)

func (c *stderrCapture) Write(p []byte) (int, error) {
	if len(c.gpu) < 6 {
		for _, l := range strings.Split(string(p), "\n") {
			if l = strings.TrimSpace(l); l != "" && len(l) < 300 && gpuLine(l) && !strings.Contains(l, "http://") {
				c.gpu = append(c.gpu, l)
			}
		}
	}
	if !c.done {
		c.head.Write(p)
		s := c.head.String()
		if strings.Contains(s, "Output #") || strings.Contains(s, "Stream mapping:") || c.head.Len() > maxHead {
			c.done = true
			if c.onHead != nil {
				c.onHead(s)
			}
		}
		return len(p), nil
	}
	c.tail = append(c.tail, p...)
	if len(c.tail) > maxTail {
		c.tail = c.tail[len(c.tail)-maxTail:]
	}
	return len(p), nil
}

// String renvoie ce qui sert à expliquer une erreur : le début s'il n'est pas terminé, sinon la fin.
func (c *stderrCapture) String() string {
	if !c.done {
		return c.head.String()
	}
	return string(c.tail)
}

// trackCache retient les pistes de chaque fichier (clé : type + uuid) pour les lectures suivantes.
type trackCache struct {
	mu sync.Mutex
	m  map[string]cachedTracks
}

type cachedTracks struct {
	tracks   []Track
	duration int // secondes, annoncée par ffmpeg (0 : inconnue)
	at       time.Time
}

func (c *trackCache) get(key string) cachedTracks {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[key]; ok && time.Since(e.at) < 24*time.Hour {
		return e
	}
	return cachedTracks{}
}

func (c *trackCache) set(key string, t []Track, duration int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]cachedTracks{}
	}
	c.m[key] = cachedTracks{t, duration, time.Now()}
}

var durationLine = regexp.MustCompile(`Duration: (\d+):(\d{2}):(\d{2})`)

// parseDuration lit la durée du fichier dans la description d'entrée de ffmpeg (0 : inconnue, ex. « N/A »).
func parseDuration(stderr string) int {
	if i := strings.Index(stderr, "Output #"); i >= 0 {
		stderr = stderr[:i]
	}
	m := durationLine.FindStringSubmatch(stderr)
	if m == nil {
		return 0
	}
	h, _ := strconv.Atoi(m[1])
	mi, _ := strconv.Atoi(m[2])
	sec, _ := strconv.Atoi(m[3])
	return h*3600 + mi*60 + sec
}

func trackKey(t source.Ref) string { return t.Kind + ":" + t.ID + ":" + t.Version }

// Tracks renvoie les pistes connues d'un film ou d'un épisode (vides tant qu'il n'a pas été converti une première fois).
func (p *Player) Tracks(t source.Ref) []Track {
	return p.tracks.get(trackKey(t)).tracks
}

// Duration renvoie la durée du fichier annoncée par ffmpeg lors d'une conversion (0 : pas encore connue).
// Utile quand la source ne la déclare pas (certains fournisseurs).
func (p *Player) Duration(t source.Ref) int {
	return p.tracks.get(trackKey(t)).duration
}

// AudioCount renvoie le nombre de pistes audio connues (0 si inconnu).
func (p *Player) AudioCount(target source.Ref) int {
	n := 0
	for _, t := range p.Tracks(target) {
		if t.Kind == "audio" {
			n++
		}
	}
	return n
}

func itoa(n int) string { return strconv.Itoa(n) }
