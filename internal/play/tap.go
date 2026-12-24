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
	"math"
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
//
// Kinoria's own reads (learning, probes) are not viewings: a tap of their own hears them from the first byte for the
// fingerprints alone, and ends with its only run.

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
	tapQueue    = 512  // chunks waiting for ffmpeg (tapChunkMax each): beyond, the tap gives up

	tapAsideMax   = 4 // places of the file with bytes set aside at a time, tapRunCommit each at most
	tapReplayWait = 8 // from byte 0, tapRunCommit times this: a replay may have to wait for its turn

	// tapSilentMax: a resumed run without a sound after tapRunCommit times this (128 MB) says that ffmpeg cannot read the
	// file from its middle. In 4K, ffmpeg can need more than 20 MB to reach a Cluster and find the audio.
	tapSilentMax = 64

	tapOverflowMax = 3 // runs ffmpeg could not keep up with before the tap lets go

	measureBatch = 10  // seconds handed to OnMeasures at a time
	tapBatches   = 300 // batches waiting for OnMeasures (50 minutes of audio, 150 kB): beyond, they are dropped

	// tapStartSlack: a first sample this close to second 0 is at second 0 (encoder delay, rounded timestamps).
	tapStartSlack = 0.1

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
	// tapChunkMax: size of the chunks waiting for ffmpeg. The network brings a few kB at a time: they are put together,
	// so that what may wait is 32 MB whatever the size of the writes.
	tapChunkMax = 64 << 10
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

	background bool // a read of Kinoria's own, not a viewing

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

	overflows int // runs ended because ffmpeg could not keep up, since the file was last started from byte 0

	// deaf: ffmpeg cannot read this file, or not fast enough. No resume is followed until it is played from byte 0 again.
	deaf bool

	fileStart float64 // timestamp the file starts at, in seconds, as told by a run from byte 0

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
	part       []byte // received, not queued yet: less than a chunk, while ffmpeg has others to read
	closed     bool   // no more bytes: queue is closed
	idle       *time.Timer

	batches  chan tapBatch // measures on their way to OnMeasures
	decoded  chan struct{} // closed once ffmpeg has ended: the next run may start its own
	finished chan struct{} // closed once the measures are given too: those of the next run may be

	onAudio    func(t source.Ref, a EpisodeAudio)
	onMeasures func(t source.Ref, container string, from int, vectors []byte)
}

// tapBatch is a few consecutive seconds of measures, the first one being second from.
type tapBatch struct {
	from    int
	vectors []byte
}

// tapAside is a stretch of the file received away from the active run. It belongs to the tap, not to a response: some
// players ask for successive ranges, each too short to say that playback has moved there.
type tapAside struct {
	off  int64
	b    []byte
	used uint64 // the higher, the more recently fed
}

func (a *tapAside) end() int64 { return a.off + int64(len(a.b)) }

// sendPart queues the chunk being put together; false if the queue is full.
func (r *tapRun) sendPart() bool {
	if len(r.part) == 0 {
		return true
	}
	select {
	case r.queue <- r.part:
		r.part = nil
		return true
	default:
		return false
	}
}

// resumed: the run does not start at the first byte of the file.
func (r *tapRun) resumed() bool { return r.start != 0 }

// tapWriter wraps the writer of a response that sends the bytes of an episode from offset on: the bytes still reach
// w unchanged, and also feed the episode's tap. Other targets: w as is.
func tapWriter(t source.Ref, offset int64, w io.Writer) io.Writer { return tapFor(t, offset, w, false) }

// tapFor is tapWriter for a viewing or, background set, for a read of Kinoria's own.
func tapFor(t source.Ref, offset int64, w io.Writer, background bool) io.Writer {
	if t.Kind != "episode" || OnAudio == nil && (background || OnMeasures == nil) || offset < 0 {
		return w
	}
	key := trackKey(t)
	taps.Lock()
	defer taps.Unlock()
	if background {
		if v := taps.m[key]; v != nil && v.listening() {
			return w // a viewing is being heard already
		}
		key += " background"
	}
	tp := taps.m[key]
	if tp == nil || !tp.touch() {
		if offset != 0 {
			return w // a file not read from its start: nothing to follow
		}
		if tp != nil {
			tp.idle.Stop() // replaced: nothing left for its timer to do
		}
		tp = &tap{t: t, key: key, background: background, used: time.Now()}
		tp.idle = time.AfterFunc(tp.keep(), tp.retire)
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
	tp.idle.Reset(tp.keep())
}

// keep is how long the tap lives without bytes: that of a background read has no pause to wait for.
func (tp *tap) keep() time.Duration {
	if tp.background {
		return tapIdle
	}
	return tapKeep
}

// listening: a run is active.
func (tp *tap) listening() bool {
	tp.mu.Lock()
	defer tp.mu.Unlock()
	return tp.run != nil
}

// retire ends the tap: its run gives what it has heard, and the next playback starts another tap.
func (tp *tap) retire() {
	taps.Lock()
	defer taps.Unlock()
	tp.mu.Lock()
	defer tp.mu.Unlock()
	if left := tp.keep() - time.Since(tp.used); left > 0 {
		tp.idle.Reset(left) // used again while the timer was firing
		return
	}
	if taps.m[tp.key] == tp {
		delete(taps.m, tp.key)
	}
	tp.retired = true
	tp.idle.Stop() // it may have been set again while firing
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
		case tp.background: // a jump: only what follows the first byte without a gap is heard
			return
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

// pushLocked queues bytes continuing the run: at once when ffmpeg waits for them, otherwise by full chunks.
func (tp *tap) pushLocked(r *tapRun, p []byte) {
	for len(p) > 0 {
		c := p[:min(len(p), tapChunkMax-len(r.part))]
		r.part = append(r.part, c...)
		if len(r.part) < tapChunkMax && len(r.queue) > 0 {
			r.pos += int64(len(c))
			break // all of p is taken
		}
		if !r.sendPart() {
			// ffmpeg cannot keep up (player reading far ahead): the run stops rather than hold playback back.
			tp.closeLocked(r)
			if tp.overflows++; tp.overflows >= tapOverflowMax {
				tp.deaf = true // it never will: the tap lets go
				tp.releaseLocked()
			}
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

// releaseLocked drops what is set aside, except a replay from byte 0 that may be waiting for its turn.
func (tp *tap) releaseLocked() {
	tp.asides = slices.DeleteFunc(tp.asides, func(a *tapAside) bool { return a.off != 0 })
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
	r := &tapRun{start: start, pos: pos, queue: make(chan []byte, tapQueue), batches: make(chan tapBatch, tapBatches),
		decoded: make(chan struct{}), finished: make(chan struct{}), onAudio: OnAudio, onMeasures: OnMeasures}
	if tp.background {
		r.onMeasures = nil
	}
	r.idle = time.AfterFunc(tapIdle, func() {
		tp.mu.Lock()
		defer tp.mu.Unlock()
		if !r.closed {
			tp.closeLocked(r)
			tp.releaseLocked()
		}
	})
	previous := tp.last
	tp.run, tp.last = r, r
	tp.live++
	tp.started++
	if start == 0 {
		tp.deaf, tp.overflows = false, 0 // a new playback of the file: tried again
	}
	in := make([]io.Reader, 0, len(lead)+1)
	for _, b := range lead {
		in = append(in, bytes.NewReader(b))
	}
	tp.follows.Go(func() {
		tp.follow(r, io.MultiReader(append(in, &queueReader{q: r.queue})...), previous)
	})
	tp.follows.Go(func() { tp.giveMeasures(r, previous) })
}

// closeLocked ends the run: ffmpeg finishes what is queued, then its result is given.
func (tp *tap) closeLocked(r *tapRun) {
	if !r.closed {
		r.closed = true
		r.sendPart()
		close(r.queue)
		r.idle.Stop()
	}
	if tp.run == r {
		tp.run = nil
	}
	if tp.background {
		tp.retired = true // read again from its start, the file gets another tap
	}
}

// giveMeasures hands the measures of a run to OnMeasures, after those of the previous one. It has its goroutine: a slow
// callback (a busy database) holds neither ffmpeg nor OnAudio.
func (tp *tap) giveMeasures(r, previous *tapRun) {
	defer close(r.finished)
	if previous != nil {
		<-previous.finished
	}
	for b := range r.batches {
		r.onMeasures(tp.t, tp.container(), b.from, b.vectors)
	}
}

// follow listens to a run until its end. One ffmpeg at a time: the run waits for the one of the previous run to end.
func (tp *tap) follow(r *tapRun, in io.Reader, previous *tapRun) {
	if previous != nil {
		<-previous.decoded
	}
	a, heard, err := tp.listen(r, in)
	close(r.batches) // listen was the only one to fill it
	tp.mu.Lock()
	// ffmpeg gone before the end of the bytes, or silent on a long resumed run: another one would do no better. (A
	// shorter one may just not have reached the audio.)
	if !r.closed || r.resumed() && !heard && r.pos-r.start >= tapSilentMax*int64(tapRunCommit) {
		tp.deaf = true
		tp.releaseLocked()
	}
	tp.closeLocked(r)
	tp.live--
	tp.mu.Unlock()
	for range r.queue { // what ffmpeg did not read
	}
	close(r.decoded)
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

// tapFilter: ashowinfo tells where the audio starts, from a side branch that ends with the first sample: a line per frame
// would cost more than the decoding (TrueHD: 1200 a second). Nothing on the way of the audio may hold samples back
// (asetnsamples): ffmpeg makes the filters anew when the layout changes inside a file, and what they hold is lost.
const tapFilter = "aresample=async=1,asplit[a][b];[b]atrim=end_sample=1,ashowinfo,anullsink;[a]anull"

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
		// ashowinfo then gives the timestamp in the file. Without it, times count from the first one ffmpeg reads: the start
		// of the file for a run from byte 0, anywhere for this one.
		args = append(args, "-copyts")
	}
	args = append(args, "-i", "pipe:0", "-map", "0:a:0", "-vn", "-sn", "-dn", "-af", tapFilter,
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
		if at, ok := parseFileStart(stderr.String()); ok {
			tp.mu.Lock()
			tp.fileStart = at
			tp.mu.Unlock()
		}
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
	lost    bool      // nothing to measure, or position never given
	from    int       // second of the first vector of batch
	batch   []byte
	dropped int // batches OnMeasures was too slow to take
}

func (tp *tap) newRunMeasures(r *tapRun, stderr *tapStderr) *runMeasures {
	return &runMeasures{tap: tp, run: r, stderr: stderr, lost: r.onMeasures == nil}
}

func (ms *runMeasures) push(s []float64) {
	if ms.lost {
		return
	}
	if ms.m != nil {
		ms.m.push(s)
		return
	}
	ms.waiting = append(ms.waiting, s...)
	if at, ok := ms.position(); ok {
		ms.begin(at)
	} else if len(ms.waiting) > tapPositionWait {
		ms.giveUp()
	}
}

// position is where the first sample of the run is in the episode, in seconds from the start of the file.
func (ms *runMeasures) position() (float64, bool) {
	at, ok := ms.stderr.position()
	if ms.run.resumed() { // the raw timestamp; a run from byte 0 is given it from the start of the file
		ms.tap.mu.Lock()
		at -= ms.tap.fileStart
		ms.tap.mu.Unlock()
	}
	if math.Abs(at) <= tapStartSlack {
		at = 0
	}
	return max(0, at), ok
}

func (ms *runMeasures) begin(at float64) {
	ms.m = newMeasurer(at, ms.add)
	ms.m.push(ms.waiting)
	ms.waiting = nil
}

// giveUp: ffmpeg does not say where the audio is. A run from byte 0 is taken to start with it; elsewhere, nothing can be
// measured.
func (ms *runMeasures) giveUp() {
	if !ms.run.resumed() {
		ms.begin(0)
		return
	}
	ms.waiting, ms.lost = nil, true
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
	if len(ms.batch) == 0 {
		return
	}
	select {
	case ms.run.batches <- tapBatch{from: ms.from, vectors: ms.batch}:
	default:
		ms.dropped++
	}
	ms.batch = nil
}

// end gives what is left once ffmpeg has ended.
func (ms *runMeasures) end() {
	ms.push(nil) // samples still waiting for their position
	if len(ms.waiting) > 0 {
		ms.giveUp()
	}
	ms.flush()
	if ms.dropped > 0 {
		slog.Warn("audio tap: measures dropped, not kept fast enough", "episode", ms.tap.t.ID, "batches", ms.dropped)
	}
}

// tapStderr reads ffmpeg's messages: it keeps their beginning (inputs, chapters) and the first position ashowinfo
// gives. The rest is thrown away.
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

var fileStartLine = regexp.MustCompile(`(?m)^\s*Duration: [^,]*, start: (-?[\d.]+)`)

// parseFileStart reads in ffmpeg's messages the timestamp the file starts at, the one it counts times from.
func parseFileStart(head string) (float64, bool) {
	m := fileStartLine.FindStringSubmatch(head)
	if m == nil {
		return 0, false
	}
	at, err := strconv.ParseFloat(m[1], 64)
	return at, err == nil
}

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
