package play

import (
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Real start of a conversion after a seek (ticket #157). The video is copied, so the conversion can only start on a
// keyframe, before the position asked for, and its timestamps always restart at 0: the page added the conversion's
// time to the position asked for and showed it ahead by up to one GOP. ffmpeg's -debug_ts gives the timestamps of the
// first packets handed to the muxer, shifted by -start: the conversion begins at start plus the smallest of them.
// The page sends a token with the stream (?seek=) and reads the real start back (SeekStart) once playback begins.

var seekToken = regexp.MustCompile(`^[a-f0-9]{16,32}$`)

// ValidSeekToken tells whether a token sent by the page can be used.
func ValidSeekToken(s string) bool { return seekToken.MatchString(s) }

type seekEntry struct {
	start float64
	at    time.Time
}

// seekKeep: how long a real start stays available to the page.
const seekKeep = 10 * time.Minute

type seekStarts struct{ m sync.Map }

func (s *seekStarts) set(token string, start float64) {
	now := time.Now()
	s.m.Range(func(k, v any) bool {
		if now.Sub(v.(seekEntry).at) > seekKeep {
			s.m.Delete(k)
		}
		return true
	})
	s.m.Store(token, seekEntry{start: start, at: now})
}

// SeekStart returns the real start (seconds in the file) of the conversion opened with this token.
func (p *Player) SeekStart(token string) (float64, bool) {
	v, ok := p.seeks.m.Load(token)
	if !ok || time.Since(v.(seekEntry).at) > seekKeep {
		return 0, false
	}
	return v.(seekEntry).start, true
}

// muxStart reads ffmpeg's -debug_ts lines and reports, once, the smallest decoding time of the first packets handed
// to the muxer (both streams start within them).
type muxStart struct {
	report func(dts float64)
	line   strings.Builder
	seen   int
	min    float64
	done   bool
}

// muxLines: first muxer packets looked at.
const muxLines = 16

var muxDTS = regexp.MustCompile(`muxer <- .*?\bdts_time:(-?[0-9.]+)`)

func (m *muxStart) write(p []byte) {
	if m.done || m.report == nil {
		return
	}
	for _, b := range p {
		if b != '\n' {
			if m.line.Len() < 1024 {
				m.line.WriteByte(b)
			}
			continue
		}
		l := m.line.String()
		m.line.Reset()
		if g := muxDTS.FindStringSubmatch(l); g != nil {
			if v, err := strconv.ParseFloat(g[1], 64); err == nil {
				if m.seen == 0 || v < m.min {
					m.min = v
				}
				m.seen++
			}
		}
		if m.seen >= muxLines {
			m.done = true
			m.report(m.min)
			return
		}
	}
}

// flush reports what was seen when ffmpeg ends early (short stream).
func (m *muxStart) flush() {
	if !m.done && m.seen > 0 && m.report != nil {
		m.done = true
		m.report(m.min)
	}
}
