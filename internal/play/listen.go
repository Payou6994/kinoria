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
	frameTime = regexp.MustCompile(`pts_time:(-?[\d.]+)`)
	frameStat = regexp.MustCompile(`lavfi\.signalstats\.(YMIN|YAVG|YHIGH|SATAVG)=([\d.]+)`)
)

// creditsPage tells from its statistics (signalstats, 0-255) whether a picture is a page of credits: text on black,
// without colour. sure: 90 % of the picture is at its black level (a page with a few names), which no scene reaches;
// likely: the picture is dark, nearly grey and not too busy (a page full of names, but also a dark grey scene).
// Measured: pages full of names up to 46 for the level 90 % of the picture stays under, 27 on average, 1.5 of mean
// saturation; night scenes measured 35 to 63 and 0.6 to 8.7.
func creditsPage(min, avg, high, sat float64) (sure, likely bool) {
	black := max(min, 16)
	sure = high <= black+4
	return sure, sure || (sat <= 1.6 && avg <= black+14 && high <= black+34)
}

// creditsJoin: key frames of credits this far apart at most belong to the same stretch (a coloured logo in between,
// key frames ten seconds apart).
const creditsJoin = 25.0

// creditsSpans reads the stretches of credits pages in ffmpeg's frame statistics (signalstats, printed by the
// metadata filter). A stretch starts on a sure page and goes on with likely ones: a dark grey scene before the
// credits is not taken for them. start shifts the times, which are counted from the start of what was decoded.
func creditsSpans(log string, start float64) []Span {
	var spans []Span
	t := -1.0
	stat := map[string]float64{}
	flush := func() {
		if t < 0 || len(stat) < 4 {
			return
		}
		at := start + t
		sure, likely := creditsPage(stat["YMIN"], stat["YAVG"], stat["YHIGH"], stat["SATAVG"])
		if n := len(spans); n > 0 && likely && at-spans[n-1].End <= creditsJoin {
			spans[n-1].End = at
			return
		}
		if sure {
			spans = append(spans, Span{Start: at, End: at})
		}
	}
	for _, line := range strings.Split(log, "\n") {
		if m := frameTime.FindStringSubmatch(line); m != nil {
			flush()
			t, _ = strconv.ParseFloat(m[1], 64)
			clear(stat)
			continue
		}
		if m := frameStat.FindStringSubmatch(line); m != nil && t >= 0 {
			stat[m[1]], _ = strconv.ParseFloat(m[2], 64)
		}
	}
	flush()
	return spans
}

// Phases: a fingerprint value covers 64 ms, and two episodes are cut at unrelated moments of their music: up to 32 ms
// apart, a value may straddle different notes and the same music may not be recognised (an opening of 40 s was only
// recognised on 10 s). Each part is fingerprinted from Phases starting points 16 ms apart; comparing one episode with
// every phase of the other (CommonPhases) finds the alignment.
const Phases = 4

// Fingerprints holds a part's fingerprint from each starting point (phase k starts k×16 ms later).
type Fingerprints [Phases][]uint32

// ListenPart returns the audio fingerprints (see Phases) of seconds of t from start (seconds), to learn a series'
// credits before its episodes are watched (ticket #268). ffmpeg reads the file through the relay, so it seeks with
// byte ranges and never sees the provider's address; only the needed part of the file is downloaded.
// With pictures, it also returns the stretches of credits pages (text on black, creditsSpans), read from the key
// frames only: the video is downloaded anyway with the sound, decoding a few frames is cheap.
func (p *Player) ListenPart(ctx context.Context, src source.Source, t source.Ref, start, seconds float64, pictures bool) (Fingerprints, []Span, error) {
	var none Fingerprints
	input, done, err := p.relay.register(src, t)
	if err != nil {
		return none, nil, err
	}
	defer done()
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return none, nil, ErrNoFFmpeg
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
		// The whole picture: black bars around a film leave its 90 % level to the scene, above black.
		args = append(args, "-t", dur, "-map", "0:v:0", "-an", "-sn", "-dn", "-fps_mode", "passthrough",
			"-vf", "scale=320:-2,signalstats,metadata=mode=print", "-f", "null", "-")
	}
	cmd := exec.CommandContext(ctx, bin, args...) // #nosec G204 -- fixed arguments, local relay address
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return none, nil, err
	}
	if err := cmd.Start(); err != nil {
		return none, nil, err
	}
	var fps [Phases]*fingerprinter
	for k := range fps {
		fps[k] = newFingerprinter()
	}
	skip := [Phases]int{} // samples phase k still skips: k×16 ms
	for k := range skip {
		skip[k] = k * fpStep / Phases
	}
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
		for k, f := range fps {
			from := min(skip[k], len(samples))
			skip[k] -= from
			f.push(samples[from:])
		}
		if rerr != nil {
			break
		}
	}
	werr := cmd.Wait()
	if ctx.Err() != nil {
		return none, nil, ctx.Err()
	}
	var heard Fingerprints
	for k, f := range fps {
		heard[k] = f.result().Head
	}
	if len(heard[0]) == 0 {
		if werr == nil {
			werr = errors.New("aucun son décodé")
		}
		return none, nil, werr
	}
	return heard, creditsSpans(stderr.String(), start), nil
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

// CommonPhases is Common between a (one phase) and the best of b's phases; StartB is corrected by the phase's delay.
func CommonPhases(a []uint32, b Fingerprints, minSeconds float64) (Match, bool) {
	var best Match
	found := false
	for k, fp := range b {
		m, ok := Common(a, fp, minSeconds)
		if ok && m.Length > best.Length {
			m.StartB += float64(k) * FingerprintHop / Phases
			best, found = m, true
		}
	}
	return best, found
}
