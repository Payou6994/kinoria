package play

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"kinoria/internal/source"
)

// Span is a stretch of an episode, in seconds.
type Span struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

var (
	frameTime  = regexp.MustCompile(`pts_time:(-?[\d.]+)`)
	frameHigh  = regexp.MustCompile(`lavfi\.signalstats\.YHIGH=([\d.]+)`)
	frameBlack = regexp.MustCompile(`lavfi\.signalstats\.YMIN=([\d.]+)`)
)

// creditsPage: at most this far above the picture's black, the level 90 % of its pixels stay under. A page of
// credits is black but for its text (the level is the black itself); a dark scene, even at night, is not (a night
// scene measured 35 to 63 on 0-255, its credits 16, black being 16).
const creditsPage = 4

// creditsJoin: key frames of credits this far apart at most belong to the same stretch (a busier page in between,
// key frames ten seconds apart).
const creditsJoin = 25.0

// creditsSpans reads the stretches of credits pages in ffmpeg's frame statistics (signalstats, printed by the
// metadata filter). start shifts the times, which are counted from the start of what was decoded.
func creditsSpans(log string, start float64) []Span {
	var spans []Span
	t := -1.0
	floor := -1.0
	for _, line := range strings.Split(log, "\n") {
		if m := frameTime.FindStringSubmatch(line); m != nil {
			t, _ = strconv.ParseFloat(m[1], 64)
			floor = -1
			continue
		}
		if m := frameBlack.FindStringSubmatch(line); m != nil && t >= 0 {
			floor, _ = strconv.ParseFloat(m[1], 64)
			continue
		}
		m := frameHigh.FindStringSubmatch(line)
		if m == nil || t < 0 || floor < 0 {
			continue
		}
		high, _ := strconv.ParseFloat(m[1], 64)
		at := start + t
		t = -1
		if high > max(floor, 16)+creditsPage {
			continue
		}
		if n := len(spans); n > 0 && at-spans[n-1].End <= creditsJoin {
			spans[n-1].End = at
			continue
		}
		spans = append(spans, Span{Start: at, End: at})
	}
	return spans
}

// ListenPart returns the audio fingerprint of seconds of t from start (seconds), to learn a series' credits before
// its episodes are watched (ticket #268). ffmpeg reads the file through the relay, so it seeks with byte ranges and never sees the
// provider's address; only the needed part of the file is downloaded.
// With pictures, it also returns the stretches of credits pages (text on black, creditsSpans), read from the key
// frames only: the video is downloaded anyway with the sound, decoding a few frames is cheap.
func (p *Player) ListenPart(ctx context.Context, src source.Source, t source.Ref, start, seconds float64, pictures bool) ([]uint32, []Span, error) {
	input, done, err := p.relay.register(src, t)
	if err != nil {
		return nil, nil, err
	}
	defer done()
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, nil, ErrNoFFmpeg
	}
	level := "error"
	if pictures {
		level = "info" // blackdetect speaks at this level
	}
	args := []string{"-hide_banner", "-loglevel", level, "-nostats"}
	if pictures {
		args = append(args, "-skip_frame:v", "nokey")
	}
	if start > 0 {
		args = append(args, "-ss", strconv.FormatFloat(start, 'f', 1, 64))
	}
	dur := strconv.FormatFloat(seconds, 'f', 1, 64)
	args = append(args, "-i", input, "-t", dur,
		"-map", "0:a:0", "-vn", "-sn", "-dn", "-ac", "1", "-ar", strconv.Itoa(tapRate), "-f", "s16le", "pipe:1")
	if pictures {
		// The middle of the picture only: black bars around a film are not credits.
		args = append(args, "-t", dur, "-map", "0:v:0", "-an", "-sn", "-dn", "-fps_mode", "passthrough",
			"-vf", "crop=iw*0.8:ih*0.7,scale=160:-2,signalstats,metadata=mode=print", "-f", "null", "-")
	}
	cmd := exec.CommandContext(ctx, bin, args...) // #nosec G204 -- fixed arguments, local relay address
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	fp := newFingerprinter()
	r := bufio.NewReaderSize(out, 64<<10)
	buf := make([]byte, 32<<10)
	samples := make([]float64, 0, len(buf)/2)
	for {
		n, rerr := io.ReadFull(r, buf)
		n -= n % 2
		samples = samples[:0]
		for i := 0; i < n; i += 2 {
			v := float64(binary.LittleEndian.Uint16(buf[i:]))
			if v >= 32768 {
				v -= 65536
			}
			samples = append(samples, v)
		}
		fp.push(samples)
		if rerr != nil {
			break
		}
	}
	werr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	head := fp.result().Head
	if len(head) == 0 {
		if werr == nil {
			werr = errors.New("aucun son décodé")
		}
		return nil, nil, werr
	}
	return head, creditsSpans(stderr.String(), start), nil
}

// ProbeFile returns what ffprobe says of t's container (duration, chapters), read through the relay: a few small
// requests (the container's header and index).
func (p *Player) ProbeFile(ctx context.Context, src source.Source, t source.Ref) (string, error) {
	input, done, err := p.relay.register(src, t)
	if err != nil {
		return "", err
	}
	defer done()
	bin, err := exec.LookPath("ffprobe")
	if err != nil {
		return "", ErrNoFFmpeg
	}
	out, err := exec.CommandContext(ctx, bin, "-v", "error", "-show_entries", // #nosec G204 -- fixed arguments, local relay address
		"format=duration,size:chapter=start_time,end_time:chapter_tags=title", "-of", "compact", input).Output()
	return string(out), err
}

// ParseProbe reads the chapters of ProbeFile's answer.
func ParseProbe(out string) []Chapter {
	var chs []Chapter
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, "chapter|") {
			continue
		}
		var c Chapter
		for _, f := range strings.Split(strings.TrimSpace(line), "|")[1:] {
			k, v, _ := strings.Cut(f, "=")
			switch k {
			case "start_time":
				c.Start, _ = strconv.ParseFloat(v, 64)
			case "end_time":
				c.End, _ = strconv.ParseFloat(v, 64)
			case "tag:title":
				c.Title = v
			}
		}
		chs = append(chs, c)
	}
	return chs
}

// ProbeDuration reads the file's duration in ProbeFile's answer (0: unknown).
func ProbeDuration(out string) float64 {
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, "format|") {
			continue
		}
		for _, f := range strings.Split(strings.TrimSpace(line), "|")[1:] {
			if k, v, _ := strings.Cut(f, "="); k == "duration" {
				d, _ := strconv.ParseFloat(v, 64)
				return d
			}
		}
	}
	return 0
}
