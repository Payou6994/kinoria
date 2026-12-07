package play

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"os/exec"
	"strings"
	"sync"
	"time"

	"kinoria/internal/source"
)

// Audio taps (tickets #142 and #150): the opening and end credits of an episode are found by comparing its audio with
// other episodes of the series. The audio comes from the bytes Kinoria already relays to the player (direct playback
// or conversion): no extra provider connection, nothing read without a viewer. A tap only follows a file read from
// its first byte, without a gap (the player may jump to the end for the index and come back: the bytes it reads
// again are skipped); a seek forward ends it, with what it has heard so far.

// EpisodeAudio is what a tap heard of an episode: fingerprints of its first and last minutes, and its chapters.
type EpisodeAudio struct {
	Head      []uint32  // fingerprint of the first HeadSeconds (one value per FingerprintHop)
	Tail      []uint32  // fingerprint of the last minutes heard
	TailStart float64   // position of Tail's first value, in seconds
	Heard     float64   // seconds of audio heard from the start
	Chapters  []Chapter // chapters of the file (intro, credits… when the file names them)
}

// Chapter is a chapter of the file, as ffmpeg describes it.
type Chapter struct {
	Start, End float64 // seconds
	Title      string
}

const (
	// HeadSeconds: the opening credits are looked for in the first ten minutes, the end credits in the last ten.
	HeadSeconds = 600
	tapRate     = 8000 // Hz, mono: enough for the fingerprint, 16 kB per second of audio
	tapQueue    = 512  // chunks waiting for ffmpeg (64 kB each at most): beyond, the tap gives up
	tapChunkMax = 64 << 10
)

// tapIdle: without new bytes for this long, the playback has stopped feeding the tap: what it heard is kept.
var tapIdle = 2 * time.Minute

// OnAudio, if set, receives what a tap heard of an episode, once its playback has stopped feeding it.
var OnAudio func(t source.Ref, a EpisodeAudio)

var taps = struct {
	sync.Mutex
	m map[string]*tap
}{m: map[string]*tap{}}

type tap struct {
	mu    sync.Mutex
	pos   int64 // contiguous bytes received from the start of the file
	queue chan []byte
	done  bool
	idle  *time.Timer
}

// tapWriter wraps the writer of a response that sends the bytes of an episode from offset on: the bytes still reach
// w unchanged, and those continuing the file from its start also feed the episode's tap. Other targets: w as is.
func tapWriter(t source.Ref, offset int64, w io.Writer) io.Writer {
	if t.Kind != "episode" || OnAudio == nil || offset < 0 {
		return w
	}
	key := trackKey(t)
	taps.Lock()
	tp := taps.m[key]
	if tp == nil || tp.closed() {
		if offset != 0 {
			taps.Unlock()
			return w // a file not read from its start: nothing to follow
		}
		tp = newTap(t, key)
		taps.m[key] = tp
	}
	taps.Unlock()
	return &tapTee{w: w, tap: tp, off: offset}
}

type tapTee struct {
	w   io.Writer
	tap *tap
	off int64 // position in the file of the next byte written
}

func (tt *tapTee) Write(p []byte) (int, error) {
	n, err := tt.w.Write(p)
	if n > 0 {
		tt.tap.feed(tt.off, p[:n])
		tt.off += int64(n)
	}
	return n, err
}

func (tp *tap) closed() bool {
	tp.mu.Lock()
	defer tp.mu.Unlock()
	return tp.done
}

// feed hands the tap the bytes at offset off: only the part that continues what it has, without a gap.
func (tp *tap) feed(off int64, p []byte) {
	tp.mu.Lock()
	defer tp.mu.Unlock()
	if tp.done {
		return
	}
	end := off + int64(len(p))
	if off > tp.pos || end <= tp.pos {
		return // a gap (seek forward) or bytes already heard
	}
	p = p[tp.pos-off:]
	for len(p) > 0 {
		c := p[:min(len(p), tapChunkMax)]
		select {
		case tp.queue <- append([]byte(nil), c...):
		default:
			// ffmpeg cannot keep up (player reading far ahead): the tap stops rather than hold playback back.
			tp.stopLocked()
			return
		}
		p = p[len(c):]
	}
	tp.pos = end
	tp.idle.Reset(tapIdle)
}

func (tp *tap) stopLocked() {
	if !tp.done {
		tp.done = true
		close(tp.queue)
	}
}

func newTap(t source.Ref, key string) *tap {
	tp := &tap{queue: make(chan []byte, tapQueue)}
	tp.idle = time.AfterFunc(tapIdle, func() {
		tp.mu.Lock()
		tp.stopLocked()
		tp.mu.Unlock()
	})
	go func() {
		a, err := tp.listen()
		tp.idle.Stop()
		taps.Lock()
		if taps.m[key] == tp {
			delete(taps.m, key)
		}
		taps.Unlock()
		if err != nil && a.Heard == 0 {
			slog.Info("audio tap: nothing heard", "episode", t.ID, "err", err)
			return
		}
		slog.Info("audio tap: episode heard", "episode", t.ID, "seconds", int(a.Heard), "chapters", len(a.Chapters))
		if OnAudio != nil {
			OnAudio(t, a)
		}
	}()
	return tp
}

// queueReader reads the tap's chunks in order, until the tap stops.
type queueReader struct {
	q   chan []byte
	cur []byte
}

func (r *queueReader) Read(p []byte) (int, error) {
	for len(r.cur) == 0 {
		c, ok := <-r.q
		if !ok {
			return 0, io.EOF
		}
		r.cur = c
	}
	n := copy(p, r.cur)
	r.cur = r.cur[n:]
	return n, nil
}

// listen decodes the tap's bytes with ffmpeg (first audio track, mono, 8 kHz) and fingerprints the audio as it comes.
func (tp *tap) listen() (EpisodeAudio, error) {
	var a EpisodeAudio
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		tp.drain()
		return a, ErrNoFFmpeg
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Arguments built here, no shell; the input is standard input.
	cmd := exec.CommandContext(ctx, bin, "-hide_banner", "-loglevel", "info", "-nostats", // #nosec G204 -- fixed arguments
		"-i", "pipe:0", "-map", "0:a:0", "-vn", "-sn", "-dn", "-ac", "1", "-ar", "8000", "-f", "s16le", "pipe:1")
	cmd.Stdin = &queueReader{q: tp.queue}
	head := &headCapture{}
	cmd.Stderr = head
	out, err := cmd.StdoutPipe()
	if err != nil {
		tp.drain()
		return a, err
	}
	if err := cmd.Start(); err != nil {
		tp.drain()
		return a, err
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
			// Signed 16-bit little-endian sample, read without an integer conversion.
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
	tp.drain()
	a = fp.result()
	a.Chapters = parseChapters(head.String())
	if werr != nil && !errors.Is(werr, context.Canceled) {
		return a, werr
	}
	return a, nil
}

// drain empties the queue once ffmpeg has stopped, so that feed never blocks on it.
func (tp *tap) drain() {
	tp.mu.Lock()
	tp.stopLocked()
	tp.mu.Unlock()
	for range tp.queue {
	}
}

// headCapture keeps the beginning of ffmpeg's output (inputs, chapters).
type headCapture struct{ b strings.Builder }

func (h *headCapture) Write(p []byte) (int, error) {
	if h.b.Len() < 64<<10 {
		h.b.Write(p)
	}
	return len(p), nil
}

func (h *headCapture) String() string { return h.b.String() }
