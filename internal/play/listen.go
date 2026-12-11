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

var blackLine = regexp.MustCompile(`black_start:\s*(-?[\d.]+)\s+black_end:\s*(-?[\d.]+)`)

// ListenPart returns the audio fingerprint of seconds of t from start (seconds), to learn a series' credits before
// its episodes are watched (ticket #268). ffmpeg reads the file through the relay, so it seeks with byte ranges and never sees the
// provider's address; only the needed part of the file is downloaded.
// With pictures, it also returns the stretches whose picture is almost all black (end credits: text on black),
// read from the key frames only: the video is downloaded anyway with the sound, decoding a few frames is cheap.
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
		// True black only (5 % above black) on 95 % of the picture: a credits page is black but for its text, a
		// night scene is dark but not black (it was taken for credits with looser thresholds).
		args = append(args, "-t", dur, "-map", "0:v:0", "-an", "-sn", "-dn", "-fps_mode", "passthrough",
			"-vf", "scale=320:-2,blackdetect=d=2:pic_th=0.95:pix_th=0.05", "-f", "null", "-")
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
	var blacks []Span
	for _, m := range blackLine.FindAllStringSubmatch(stderr.String(), -1) {
		a, _ := strconv.ParseFloat(m[1], 64)
		b, _ := strconv.ParseFloat(m[2], 64)
		blacks = append(blacks, Span{Start: start + a, End: start + b})
	}
	return head, blacks, nil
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
