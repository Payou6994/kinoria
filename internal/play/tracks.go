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

// Track describes an audio or subtitle track of a file, as ffmpeg announces it at startup.
// Index is the position among tracks of the same type (0: first audio track), used by "-map 0:a:N".
type Track struct {
	Kind     string `json:"kind"` // "audio" or "subtitle"
	Index    int    `json:"index"`
	Lang     string `json:"lang,omitempty"` // ISO 639-2 code (fre, eng…) as declared in the file
	Codec    string `json:"codec,omitempty"`
	Channels string `json:"channels,omitempty"` // "5.1(side)", "stereo"…
	Profile  string `json:"profile,omitempty"`  // "DTS-HD MA", "Dolby TrueHD + Dolby Atmos"…
	Title    string `json:"title,omitempty"`
	Default  bool   `json:"default,omitempty"`
	Forced   bool   `json:"forced,omitempty"`
}

var streamLine = regexp.MustCompile(`^\s*Stream #0:\d+(?:\[[^\]]*\])?(?:\(([a-zA-Z]{2,3})\))?(?:\[[^\]]*\])?: (Audio|Subtitle): ([^,\s]+)(.*)$`)

// parseTracks reads the input description ffmpeg writes at startup ("info" log level).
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
				// "(DTS-HD MA), 48000 Hz, 7.1, s32p (24 bit)": the profile follows the codec in parentheses.
				if p, ok := strings.CutPrefix(rest, " ("); ok {
					if end := strings.Index(p, ")"); end > 0 && !strings.Contains(p[:end], " / ") {
						t.Profile = p[:end]
					}
				}
				// ", 48000 Hz, 5.1(side), fltp, 640 kb/s"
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
			last = nil // another track type (video, data…)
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

// stderrCapture keeps the start of ffmpeg's error output up to the input description (to extract the tracks),
// then only the last kilobytes (to explain an error).
type stderrCapture struct {
	head   bytes.Buffer
	tail   []byte
	done   bool
	onHead func(string)
	gpu    []string // lines about GPU decoding or encoding (hwaccel, VAAPI), wherever they are
	mux    muxStart // real start after a seek (seekstart.go)
}

// gpuLine recognises an ffmpeg line about hardware acceleration (reason for a fallback to software decoding).
func gpuLine(l string) bool {
	low := strings.ToLower(l)
	return strings.Contains(low, "hwaccel") || strings.Contains(low, "libva") || strings.Contains(low, "vaapi") && (strings.Contains(low, "fail") || strings.Contains(low, "error") || strings.Contains(low, "not supported") || strings.Contains(low, "unsupported"))
}

const (
	maxHead = 64 << 10
	maxTail = 4 << 10
)

func (c *stderrCapture) Write(p []byte) (int, error) {
	c.mux.write(p)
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

// String returns what is used to explain an error: the start if it is not complete, otherwise the end.
func (c *stderrCapture) String() string {
	if !c.done {
		return c.head.String()
	}
	return string(c.tail)
}

// trackCache remembers the tracks of each file (key: type + uuid) for later playbacks.
type trackCache struct {
	mu sync.Mutex
	m  map[string]cachedTracks
}

type cachedTracks struct {
	tracks   []Track
	duration int // seconds, announced by ffmpeg (0: unknown)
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

// parseDuration reads the file duration in ffmpeg's input description (0: unknown, e.g. "N/A").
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

// Tracks returns the known tracks of a movie or an episode (empty until it has been converted once).
func (p *Player) Tracks(t source.Ref) []Track {
	return p.tracks.get(trackKey(t)).tracks
}

// Duration returns the file duration announced by ffmpeg during a conversion (0: not known yet).
// Useful when the source does not declare it (some providers).
func (p *Player) Duration(t source.Ref) int {
	return p.tracks.get(trackKey(t)).duration
}

// AudioCount returns the number of known audio tracks (0 if unknown).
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
