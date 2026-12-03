package play

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"kinoria/internal/source"
)

// Text subtitles: during a conversion, ffmpeg also writes each text subtitle track of the file as WebVTT
// to a temporary file (a single read of the stream, hence no extra connection at the provider).
// The player reads the cues as they come (Cues). Image subtitles (PGS, DVD) cannot be converted
// to text: they are ignored.

// textCodecs: subtitle codecs ffmpeg can convert to WebVTT.
var textCodecs = map[string]bool{"subrip": true, "srt": true, "ass": true, "ssa": true, "mov_text": true, "webvtt": true, "text": true}

// TextSubtitle tells that a track is a text subtitle, hence offerable in the player.
func TextSubtitle(t Track) bool { return t.Kind == "subtitle" && textCodecs[strings.ToLower(t.Codec)] }

// subsKeep: how long cues are kept after a conversion ends (the player may have got ahead).
const subsKeep = 10 * time.Minute

var sidPattern = regexp.MustCompile(`^[a-z0-9]{8,40}$`)

// ValidSID checks the subtitle session id chosen by the player.
func ValidSID(sid string) bool { return sidPattern.MatchString(sid) }

type subSession struct {
	owner string         // account and title that started the conversion
	files map[int]string // subtitle track index → WebVTT file
	ended time.Time      // end of the conversion (zero while it runs)
	read  map[int]*cueCache
}

// cueCache: cues of a track already read, and where the file was read up to (ticket #158: the whole file used
// to be read and parsed again at every poll, every 3 s, for the length of the film).
type cueCache struct {
	mu   sync.Mutex
	off  int64
	cues []Cue
}

type subStore struct {
	mu   sync.Mutex
	root string
	m    map[string]*subSession
}

// begin prepares the extraction of a file's known text subtitles for session sid and returns the ffmpeg
// outputs to add, plus the function to call at the end of the conversion. Nothing if the tracks are not known yet.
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
		// Files left by a previous server start.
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
		return nil, func() {} // id already taken by another account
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

// cleanLocked deletes sessions ended more than subsKeep ago.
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

// Cue is a subtitle cue, in seconds from the start of the converted stream.
type Cue struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Text  string  `json:"text"`
}

// Cues returns the cues of track track written since the n-th one (from), and whether the conversion has ended.
// ok is false if the session is unknown, belongs to another account, or does not contain this track.
func (p *Player) Cues(sid, owner string, track, from int) (cues []Cue, ended, ok bool) {
	s := &p.subs
	s.mu.Lock()
	sess := s.m[sid]
	var file string
	var cache *cueCache
	if sess != nil && sess.owner == owner {
		file, ok = sess.files[track]
		ended = !sess.ended.IsZero()
		if ok {
			if sess.read == nil {
				sess.read = map[int]*cueCache{}
			}
			if cache = sess.read[track]; cache == nil {
				cache = &cueCache{}
				sess.read[track] = cache
			}
		}
	}
	s.mu.Unlock()
	if !ok {
		return nil, false, false
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.readMore(file, ended)
	all := cache.cues
	if from < 0 || from > len(all) {
		from = len(all)
	}
	return slices.Clone(all[from:]), ended, true
}

// readMore parses what was written since the last read, up to the last complete cue (blank line); everything
// once the conversion has ended.
func (c *cueCache) readMore(file string, ended bool) {
	f, err := os.Open(file) // #nosec G304 -- path set by beginSubs (temporary folder + validated id)
	if err != nil {
		return // file not created yet
	}
	defer f.Close()
	if _, err := f.Seek(c.off, io.SeekStart); err != nil {
		return
	}
	data, err := io.ReadAll(f)
	if err != nil || len(data) == 0 {
		return
	}
	cut := len(data)
	if !ended && data[len(data)-1] != '\n' {
		// Last cue being written (ffmpeg writes each cue in one block): read up to the previous blank line.
		i := bytes.LastIndex(data, []byte("\n\n"))
		if i < 0 {
			return
		}
		cut = i + 2
	}
	cues, _ := parseVTT(data[:cut])
	c.cues = append(c.cues, cues...)
	c.off += int64(cut)
}

var cueTiming = regexp.MustCompile(`^((?:\d+:)?\d{1,2}:\d{2}[.,]\d{3})\s+-->\s+((?:\d+:)?\d{1,2}:\d{2}[.,]\d{3})`)

// parseVTT reads the cues of a WebVTT file (plain text, style tags kept as is).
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

// vttTime converts "hh:mm:ss.mmm" or "mm:ss.mmm" to seconds.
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
