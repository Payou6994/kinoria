package play

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"kinoria/internal/source"
)

// Audio taps: the opening and end credits of an episode are found by comparing its audio with
// other episodes of the series. The audio comes from the bytes Kinoria already relays to the player (direct playback
// or conversion): no extra provider connection, nothing read without a viewer.
//
// A tap listens by runs: a run is a stretch of the file without a gap, decoded by one ffmpeg. The first run starts at
// the first byte of the file; the bytes the player reads again are skipped. Bytes elsewhere (the index at the end of
// the file, a seek) are set aside until there are enough of them to say that playback has moved there: the run then
// ends with what it has heard, and in a Matroska file a new one follows, its ffmpeg being given the header of the file
// first. Such a resumed run only gives measures: fingerprints and chapters need the file from its start.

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

	tapAsideMax   = 4 // places of the file with bytes set aside at a time, tapRunCommit each at most
	tapReplayWait = 8 // from byte 0, tapRunCommit times this: a replay may have to wait for its turn

	measureBatch = 10 // seconds handed to OnMeasures at a time

	// tapPositionWait: samples of a resumed run kept until ffmpeg has said where they are (a minute; it says so before
	// giving the first one).
	tapPositionWait = 60 * tapRate
)

// tapIdle: without new bytes for this long, the playback has stopped feeding the run: what it heard is given.
var tapIdle = 2 * time.Minute

// tapKeep: a tap outlives its run by this long without bytes, so that a playback paused for a while is followed again.
var tapKeep = 30 * time.Minute

var (
	// tapRunCommit: contiguous bytes that must be sent away from the active run for playback to have moved there.
	tapRunCommit = 2 << 20
	// tapHeaderMax: a Matroska header (attached fonts included) larger than this is not kept: no resume followed.
	tapHeaderMax = 8 << 20
)

// OnAudio, if set, receives what a tap heard of an episode, once its playback has stopped feeding it.
var OnAudio func(t source.Ref, a EpisodeAudio)

// OnMeasures, if set, receives the measures (measures.go) of an episode while it plays: vectors holds one vector of
// MeasureSize bytes per second, for consecutive seconds from from on. container is "mkv" or "other". The calls for one
// tap follow one another; the slice belongs to the callee.
var OnMeasures func(t source.Ref, container string, from int, vectors []byte)

// taps.Mutex may be held when taking a tap's mu, never the other way round.
var taps = struct {
	sync.Mutex
	m map[string]*tap
}{m: map[string]*tap{}}

var (
	matroskaMagic   = []byte{0x1A, 0x45, 0xDF, 0xA3}
	matroskaCluster = []byte{0x1F, 0x43, 0xB6, 0x75}
	matroskaSeekID  = []byte{0x53, 0xAB, 0x84} // SeekID of four bytes, in a SeekHead: an element ID follows, as data
)

// tap follows the playback of one episode; it leaves taps.m after tapKeep without bytes.
type tap struct {
	t   source.Ref
	key string

	follows sync.WaitGroup // goroutines of the runs, callbacks included

	mu      sync.Mutex // everything below; never held while waiting
	retired bool
	idle    *time.Timer
	used    time.Time // last bytes, or last response started
	asides  []*tapAside
	run     *tapRun // the active run, nil when none is
	last    *tapRun // the last run started, active or not
	live    int     // runs whose ffmpeg has not ended: the active one and at most one that is finishing
	started int     // runs started so far

	overflows int // runs ended because ffmpeg could not keep up

	deaf bool // ffmpeg cannot read this file: no resume is followed any more

	// The start of the file, up to its first Cluster: what ffmpeg needs before bytes from the middle.
	header     []byte
	headerDone bool // the header is complete, or given up (header nil)
	matroska   bool
}

// tapRun is a stretch of the file heard without a gap. Its fields are protected by the tap's mu, except those set once
// at its start.
type tapRun struct {
	start, pos int64 // bytes of the file received: from start to pos
	queue      chan []byte
	closed     bool // no more bytes: queue is closed
	idle       *time.Timer

	finished   chan struct{} // closed once ffmpeg has ended and the measures are given
	onAudio    func(t source.Ref, a EpisodeAudio)
	onMeasures func(t source.Ref, container string, from int, vectors []byte)
}

// tapAside is a stretch of the file received away from the active run. It belongs to the tap, not to a response: some
// players ask for successive ranges, each too short to say that playback has moved there.
type tapAside struct {
	off  int64
	b    []byte
	used uint64 // the higher, the more recently fed
}

func (a *tapAside) end() int64 { return a.off + int64(len(a.b)) }

// resumed: the run does not start at the first byte of the file.
func (r *tapRun) resumed() bool { return r.start != 0 }

// tapWriter wraps the writer of a response that sends the bytes of an episode from offset on: the bytes still reach
// w unchanged, and also feed the episode's tap. Other targets: w as is.
func tapWriter(t source.Ref, offset int64, w io.Writer) io.Writer {
	if t.Kind != "episode" || OnAudio == nil && OnMeasures == nil || offset < 0 {
		return w
	}
	key := trackKey(t)
	taps.Lock()
	defer taps.Unlock()
	tp := taps.m[key]
	if tp == nil || !tp.touch() {
		if offset != 0 {
			return w // a file not read from its start: nothing to follow
		}
		tp = &tap{t: t, key: key, used: time.Now()}
		tp.idle = time.AfterFunc(tapKeep, tp.retire)
		taps.m[key] = tp
	}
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

// touch puts off the end of the tap; false if it has already ended.
func (tp *tap) touch() bool {
	tp.mu.Lock()
	defer tp.mu.Unlock()
	if tp.retired {
		return false
	}
	tp.usedLocked()
	return true
}

func (tp *tap) usedLocked() {
	tp.used = time.Now()
	tp.idle.Reset(tapKeep)
}

// retire ends the tap: its run gives what it has heard, and the next playback starts another tap.
func (tp *tap) retire() {
	taps.Lock()
	defer taps.Unlock()
	tp.mu.Lock()
	defer tp.mu.Unlock()
	if left := tapKeep - time.Since(tp.used); left > 0 {
		tp.idle.Reset(left) // used again while the timer was firing
		return
	}
	if taps.m[tp.key] == tp {
		delete(taps.m, tp.key)
	}
	tp.retired = true
	tp.header, tp.asides = nil, nil
	if tp.run != nil {
		tp.closeLocked(tp.run)
	}
}

// feed hands the tap the bytes p sent to the player, at offset off of the file. It never waits: neither for ffmpeg nor for
// a callback.
func (tp *tap) feed(off int64, p []byte) {
	tp.mu.Lock()
	defer tp.mu.Unlock()
	if tp.retired {
		return
	}
	tp.usedLocked()
	tp.headerLocked(off, p)
	for len(p) > 0 {
		r := tp.run
		if r == nil && off == 0 && tp.live < 2 {
			tp.startLocked(0, 0)
			continue
		}
		n := int64(len(p))
		switch {
		case r != nil && off == r.pos:
			tp.pushLocked(r, p)
			return
		case r != nil && off >= r.start && off < r.pos: // already heard
			n = min(n, r.pos-off)
		default: // a jump
			if r != nil && off < r.start {
				n = min(n, r.start-off)
			}
			n = tp.asideLocked(off, p[:n])
		}
		off += n
		p = p[n:]
	}
}

// pushLocked queues bytes continuing the run.
func (tp *tap) pushLocked(r *tapRun, p []byte) {
	for len(p) > 0 {
		c := p[:min(len(p), tapChunkMax)]
		select {
		case r.queue <- append([]byte(nil), c...):
		default:
			// ffmpeg cannot keep up (player reading far ahead): the run stops rather than hold playback back.
			tp.overflows++
			tp.closeLocked(r)
			return
		}
		r.pos += int64(len(c))
		p = p[len(c):]
	}
	r.idle.Reset(tapIdle)
	tp.asides = slices.DeleteFunc(tp.asides, func(a *tapAside) bool { return a.off >= r.start && a.end() <= r.pos })
}

// asideLocked sets aside bytes that do not continue the active run, and returns how many it dealt with. Once there are
// tapRunCommit of them in a row, whatever the responses they came by, playback has moved there: they start a new run.
func (tp *tap) asideLocked(off int64, p []byte) int64 {
	var a *tapAside
	last := uint64(0)
	for _, o := range tp.asides {
		last = max(last, o.used)
		if off >= o.off && off <= o.end() && (a == nil || o.off < a.off) {
			a = o
		}
	}
	start := off
	if a != nil {
		start = a.off
	}
	if start != 0 && (tp.deaf || tp.headerDone && tp.header == nil || OnMeasures == nil) {
		return int64(len(p)) // no run can start here
	}
	if a == nil {
		if len(tp.asides) >= tapAsideMax {
			tp.dropLocked(slices.MinFunc(tp.asides, func(x, y *tapAside) int { return cmp.Compare(x.used, y.used) }))
		}
		a = &tapAside{off: off}
		tp.asides = append(tp.asides, a)
	}
	a.used = last + 1
	limit := tapRunCommit
	if start == 0 {
		limit *= tapReplayWait
	}
	known := min(a.end()-off, int64(len(p))) // bytes read again
	n := min(len(p)-int(known), limit-len(a.b))
	a.b = append(a.b, p[known:int(known)+n]...)
	done := known + int64(n)
	if len(a.b) < tapRunCommit {
		return done
	}
	if tp.live >= 2 || start != 0 && !tp.headerDone {
		// The previous change of run is still being digested, or the header is not known yet. A replay from byte 0 waits:
		// without its first bytes it would not be heard whole.
		if len(a.b) >= limit {
			tp.dropLocked(a)
		}
		return done
	}
	tp.dropLocked(a)
	if tp.run != nil {
		tp.closeLocked(tp.run)
	}
	if start == 0 {
		tp.startLocked(0, a.end(), a.b)
	} else {
		tp.startLocked(start, a.end(), tp.header, a.b)
	}
	return done
}

func (tp *tap) dropLocked(a *tapAside) {
	tp.asides = slices.DeleteFunc(tp.asides, func(o *tapAside) bool { return o == a })
}

// headerLocked keeps the start of the file up to its first Cluster, if it is a Matroska file.
func (tp *tap) headerLocked(off int64, p []byte) {
	have := int64(len(tp.header))
	if tp.headerDone || off > have || off+int64(len(p)) <= have {
		return
	}
	p = p[have-off:]
	for len(p) > 0 {
		c := p[:min(len(p), tapChunkMax)]
		p = p[len(c):]
		from := max(0, len(tp.header)-len(matroskaCluster)+1) // the ID may straddle two writes
		tp.header = append(tp.header, c...)
		if !tp.matroska && len(tp.header) >= len(matroskaMagic) {
			tp.matroska = bytes.HasPrefix(tp.header, matroskaMagic)
			if !tp.matroska {
				tp.header, tp.headerDone = nil, true
				return
			}
		}
		i := firstCluster(tp.header, from)
		switch {
		case i >= 0 && i <= tapHeaderMax:
			tp.header, tp.headerDone = bytes.Clone(tp.header[:i]), true
			return
		case len(tp.header) > tapHeaderMax:
			tp.header, tp.headerDone = nil, true
			return
		}
	}
}

// firstCluster is the position in b of the first Cluster starting at from or after, -1 if there is none. A Cluster ID
// listed in a SeekHead is not one; the bytes before from tell it too.
func firstCluster(b []byte, from int) int {
	for {
		i := bytes.Index(b[from:], matroskaCluster)
		if i < 0 {
			return -1
		}
		if !bytes.HasSuffix(b[:from+i], matroskaSeekID) {
			return from + i
		}
		from += i + len(matroskaCluster)
	}
}

func (tp *tap) container() string {
	tp.mu.Lock()
	defer tp.mu.Unlock()
	if tp.matroska {
		return "mkv"
	}
	return "other"
}

// startLocked starts a run at start; lead is what its ffmpeg reads before the queue, the file being heard up to pos.
func (tp *tap) startLocked(start, pos int64, lead ...[]byte) {
	r := &tapRun{start: start, pos: pos, queue: make(chan []byte, tapQueue), finished: make(chan struct{}),
		onAudio: OnAudio, onMeasures: OnMeasures}
	r.idle = time.AfterFunc(tapIdle, func() {
		tp.mu.Lock()
		defer tp.mu.Unlock()
		tp.closeLocked(r)
	})
	var previous chan struct{}
	if tp.last != nil {
		previous = tp.last.finished
	}
	tp.run, tp.last = r, r
	tp.live++
	tp.started++
	if start == 0 {
		tp.deaf = false // a new playback of the file: tried again
	}
	in := make([]io.Reader, 0, len(lead)+1)
	for _, b := range lead {
		in = append(in, bytes.NewReader(b))
	}
	tp.follows.Go(func() {
		tp.follow(r, io.MultiReader(append(in, &queueReader{q: r.queue})...), previous)
	})
}

// closeLocked ends the run: ffmpeg finishes what is queued, then its result is given.
func (tp *tap) closeLocked(r *tapRun) {
	if !r.closed {
		r.closed = true
		close(r.queue)
		r.idle.Stop()
	}
	if tp.run == r {
		tp.run = nil
	}
}

// follow listens to a run until its end. One ffmpeg at a time: the run waits for the previous one to finish.
func (tp *tap) follow(r *tapRun, in io.Reader, previous chan struct{}) {
	if previous != nil {
		<-previous
	}
	a, heard, err := tp.listen(r, in)
	tp.mu.Lock()
	// ffmpeg gone before the end of the bytes, or silent on a long resumed run: another one would do no better. (A short
	// one may just not have reached a Cluster.)
	if !r.closed || r.resumed() && !heard && r.pos-r.start >= 8*int64(tapRunCommit) {
		tp.deaf = true
	}
	tp.closeLocked(r)
	tp.live--
	tp.mu.Unlock()
	for range r.queue { // what ffmpeg did not read
	}
	close(r.finished)
	switch {
	case err != nil && !heard:
		slog.Info("audio tap: nothing heard", "episode", tp.t.ID, "byte", r.start, "err", err)
	case r.resumed():
		slog.Info("audio tap: resumed playback heard", "episode", tp.t.ID, "byte", r.start)
	default:
		slog.Info("audio tap: episode heard", "episode", tp.t.ID, "seconds", int(a.Heard), "chapters", len(a.Chapters))
		if r.onAudio != nil {
			r.onAudio(tp.t, a)
		}
	}
}

// queueReader reads a run's chunks in order, until the run is closed.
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

// listen decodes a run with ffmpeg (first audio track, mono, 8 kHz) and measures the audio as it comes; the audio of a
// run from the start of the file is also fingerprinted. heard: ffmpeg gave some audio.
func (tp *tap) listen(r *tapRun, in io.Reader) (a EpisodeAudio, heard bool, err error) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return a, false, ErrNoFFmpeg
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	args := []string{"-hide_banner", "-loglevel", "info", "-nostats"}
	if r.resumed() {
		args = append(args, "-copyts") // ashowinfo then gives the position in the episode
	}
	args = append(args, "-i", "pipe:0", "-map", "0:a:0", "-vn", "-sn", "-dn", "-af", "ashowinfo,aresample=async=1",
		"-ac", "1", "-ar", "8000", "-f", "s16le", "pipe:1")
	// Arguments built here, no shell; the input is standard input.
	cmd := exec.CommandContext(ctx, bin, args...) // #nosec G204 -- fixed arguments
	cmd.Stdin = in
	stderr := newTapStderr()
	cmd.Stderr = stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return a, false, err
	}
	if err := cmd.Start(); err != nil {
		return a, false, err
	}
	var fp *fingerprinter
	if !r.resumed() {
		fp = newFingerprinter()
	}
	ms := tp.newRunMeasures(r, stderr)
	rd := bufio.NewReaderSize(out, 64<<10)
	buf := make([]byte, 32<<10)
	samples := make([]float64, 0, len(buf)/2)
	for {
		n, rerr := io.ReadFull(rd, buf)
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
		heard = heard || n > 0
		if fp != nil {
			fp.push(samples)
		}
		ms.push(samples)
		if rerr != nil {
			break
		}
	}
	werr := cmd.Wait() // ffmpeg's messages are all read once it returns
	ms.end()
	if fp != nil {
		a = fp.result()
		a.Chapters = parseChapters(stderr.String())
		heard = a.Heard > 0
	}
	if werr != nil && !errors.Is(werr, context.Canceled) {
		return a, heard, werr
	}
	return a, heard, nil
}

// runMeasures measures the audio of a run and hands the vectors over by batches.
type runMeasures struct {
	tap     *tap
	run     *tapRun
	stderr  *tapStderr
	m       *measurer // nil until the position of the first sample is known
	waiting []float64 // samples received before that
	lost    bool      // position never given: nothing can be measured
	from    int       // second of the first vector of batch
	batch   []byte
}

func (tp *tap) newRunMeasures(r *tapRun, stderr *tapStderr) *runMeasures {
	ms := &runMeasures{tap: tp, run: r, stderr: stderr, lost: r.onMeasures == nil}
	if !r.resumed() {
		ms.m = newMeasurer(0, ms.add)
	}
	return ms
}

func (ms *runMeasures) push(s []float64) {
	if ms.lost {
		return
	}
	if ms.m == nil {
		at, ok := ms.stderr.position()
		if !ok {
			ms.waiting = append(ms.waiting, s...)
			if len(ms.waiting) > tapPositionWait {
				ms.waiting, ms.lost = nil, true
			}
			return
		}
		ms.m = newMeasurer(max(0, at), ms.add)
		ms.m.push(ms.waiting)
		ms.waiting = nil
	}
	ms.m.push(s)
}

func (ms *runMeasures) add(second int, v []byte) {
	if len(ms.batch) == 0 {
		ms.from = second
	}
	ms.batch = append(ms.batch, v...)
	if len(ms.batch) == measureBatch*MeasureSize {
		ms.flush()
	}
}

func (ms *runMeasures) flush() {
	if len(ms.batch) > 0 {
		ms.run.onMeasures(ms.tap.t, ms.tap.container(), ms.from, ms.batch)
		ms.batch = nil
	}
}

// end gives what is left once ffmpeg has ended.
func (ms *runMeasures) end() {
	ms.push(nil) // samples still waiting for their position
	ms.flush()
}

// tapStderr reads ffmpeg's messages: it keeps their beginning (inputs, chapters) and the first position ashowinfo
// gives. The rest, a line per audio frame, is thrown away.
type tapStderr struct {
	mu    sync.Mutex // written by the goroutine that copies ffmpeg's output, read by the one that listens
	head  []byte
	line  []byte // the line being received
	at    float64
	found bool
}

const (
	tapHeadMax = 64 << 10
	tapLineMax = 4 << 10
)

var positionLine = regexp.MustCompile(`^\[Parsed_ashowinfo.* pts_time:(-?[\d.]+)`)

func newTapStderr() *tapStderr { return &tapStderr{} }

func (h *tapStderr) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.found {
		return len(p), nil
	}
	h.head = append(h.head, p[:min(len(p), tapHeadMax-len(h.head))]...)
	for rest := p; len(rest) > 0 && !h.found; {
		part, after, ended := bytes.Cut(rest, []byte("\n"))
		h.line = append(h.line, part[:min(len(part), tapLineMax-len(h.line))]...)
		if ended {
			if m := positionLine.FindSubmatch(h.line); m != nil {
				if at, err := strconv.ParseFloat(string(m[1]), 64); err == nil {
					h.at, h.found = at, true
				}
			}
			h.line = h.line[:0]
		}
		rest = after
	}
	return len(p), nil
}

// position is where the first audio frame is, in seconds, once ffmpeg has said it.
func (h *tapStderr) position() (float64, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.at, h.found
}

func (h *tapStderr) String() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return string(h.head)
}
