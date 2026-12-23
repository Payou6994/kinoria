package play

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"kinoria/internal/source"
)

// A player reads the start of the file, jumps to its end (index), then comes back a little before where it stopped:
// the tap hears the whole audio once, and reads the chapters.
func TestTapHearsContiguousPlayback(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg absent")
	}
	dir := t.TempDir()
	meta := filepath.Join(dir, "meta.txt")
	if err := os.WriteFile(meta, []byte(";FFMETADATA1\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=0\nEND=12000\ntitle=Intro\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=12000\nEND=40000\ntitle=Episode\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "ep.mkv")
	gen := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=40",
		"-f", "lavfi", "-i", "color=c=black:s=320x180:d=40", "-i", meta, "-map", "1:v", "-map", "0:a", "-map_chapters", "2",
		"-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-shortest", file)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Skipf("test file not made: %v %s", err, out)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan EpisodeAudio, 1)
	old, oldIdle := OnAudio, tapIdle
	OnAudio, tapIdle = func(_ source.Ref, a EpisodeAudio) { got <- a }, 300*time.Millisecond
	defer func() { OnAudio, tapIdle = old, oldIdle }()

	ref := source.Ref{Kind: "episode", ID: "tap-test"}
	cut := len(data) / 3
	var sink bytes.Buffer
	_, _ = tapWriter(ref, 0, &sink).Write(data[:cut])
	_, _ = tapWriter(ref, int64(len(data)-1000), &sink).Write(data[len(data)-1000:]) // the index at the end: a gap
	_, _ = tapWriter(ref, int64(cut-5000), &sink).Write(data[cut-5000:])             // back a little before: continues
	select {
	case a := <-got:
		if math.Abs(a.Heard-40) > 1.5 {
			t.Fatalf("heard %.1f s of 40", a.Heard)
		}
		if len(a.Head) == 0 || len(a.Chapters) != 2 || a.Chapters[0].Title != "Intro" || a.Chapters[0].End != 12 {
			t.Fatalf("audio: head %d values, chapters %+v", len(a.Head), a.Chapters)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("tap never finished")
	}
	if sink.Len() != cut+1000+len(data)-cut+5000 {
		t.Fatalf("player got %d bytes", sink.Len())
	}
}

// Sample episodes, built once per test binary: 60 s, a 440 Hz tone for 30 s then 1760 Hz, one key frame per second.
var episodes = struct {
	sync.Mutex
	m map[string][]byte
}{m: map[string][]byte{}}

func makeEpisode(t *testing.T, ext string) []byte { return makeEpisodeWith(t, ext, 0, 0) }

// makeEpisodeWith: the audio starts delay seconds after the pictures, and the whole file at start seconds.
func makeEpisodeWith(t *testing.T, ext string, delay, start float64) []byte {
	t.Helper()
	key := fmt.Sprint(ext, delay, start)
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg absent")
	}
	episodes.Lock()
	defer episodes.Unlock()
	if data := episodes.m[key]; data != nil {
		return data
	}
	file := filepath.Join(t.TempDir(), "ep."+ext)
	shift := ""
	if delay != 0 {
		shift = fmt.Sprintf(",asetpts=PTS+%g/TB", delay)
	}
	args := []string{"-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=30", "-f", "lavfi", "-i", "sine=frequency=1760:duration=30",
		"-f", "lavfi", "-i", "color=c=black:s=320x180:r=25:d=60",
		"-filter_complex", "[0:a][1:a]concat=n=2:v=0:a=1" + shift + "[a]", "-map", "2:v", "-map", "[a]",
		"-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-c:a", "aac", "-b:a", "128k"}
	if ext == "mkv" {
		args = append(args, "-cluster_time_limit", "1000")
	} else {
		args = append(args, "-movflags", "+faststart")
	}
	if start != 0 {
		args = append(args, "-output_ts_offset", fmt.Sprint(start))
	}
	if out, err := exec.Command("ffmpeg", append(args, file)...).CombinedOutput(); err != nil {
		t.Skipf("test file not made: %v %s", err, out)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	episodes.m[key] = data
	return data
}

// tapProbe plays an episode through the tap and collects what the tap gives.
type tapProbe struct {
	t    *testing.T
	ref  source.Ref
	tap  *tap
	sent bytes.Buffer // what was written
	sink bytes.Buffer // what the player got

	mu    sync.Mutex
	given tapGiven // filled by the callbacks, under mu

	tapGiven // what the tests read: a copy of given, taken once the runs have ended
}

type tapGiven struct {
	seconds    []int // in the order received
	vectors    map[int][]byte
	batches    []int // sizes, in seconds
	containers map[string]bool
	audio      []EpisodeAudio
}

func newTapProbe(t *testing.T, commit int) *tapProbe {
	p := &tapProbe{t: t, ref: source.Ref{Kind: "episode", ID: t.Name()}}
	p.forget()
	oldAudio, oldMeasures, oldIdle, oldKeep, oldCommit, oldChunk, oldHeader := OnAudio, OnMeasures, tapIdle, tapKeep, tapRunCommit, tapChunkMax, tapHeaderMax
	t.Cleanup(func() {
		OnAudio, OnMeasures, tapIdle, tapKeep, tapRunCommit, tapChunkMax, tapHeaderMax = oldAudio, oldMeasures, oldIdle, oldKeep, oldCommit, oldChunk, oldHeader
	})
	tapIdle, tapKeep, tapRunCommit = 500*time.Millisecond, 500*time.Millisecond, commit
	OnAudio = func(_ source.Ref, a EpisodeAudio) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.given.audio = append(p.given.audio, a)
	}
	OnMeasures = func(_ source.Ref, container string, from int, v []byte) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.given.containers[container] = true
		p.given.batches = append(p.given.batches, len(v)/MeasureSize)
		for i := 0; i+MeasureSize <= len(v); i += MeasureSize {
			p.given.seconds = append(p.given.seconds, from+i/MeasureSize)
			p.given.vectors[from+i/MeasureSize] = v[i : i+MeasureSize]
		}
	}
	return p
}

// forget drops what was given so far.
func (p *tapProbe) forget() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.given = tapGiven{vectors: map[int][]byte{}, containers: map[string]bool{}}
}

// waitFollows waits for the goroutines of the tap's runs, not for ever.
func waitFollows(t *testing.T, tp *tap) {
	t.Helper()
	ended := make(chan struct{})
	go func() { tp.follows.Wait(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(30 * time.Second):
		tp.mu.Lock()
		defer tp.mu.Unlock()
		t.Fatalf("a run is blocked: its goroutines have not ended after 30 s (%d runs started, %d with ffmpeg not ended)", tp.started, tp.live)
	}
}

// collect waits for the goroutines of the runs, callbacks included, then copies what they gave.
func (p *tapProbe) collect() {
	p.t.Helper()
	waitFollows(p.t, p.tap)
	p.mu.Lock()
	defer p.mu.Unlock()
	g := p.given
	p.tapGiven = tapGiven{seconds: slices.Clone(g.seconds), vectors: maps.Clone(g.vectors), batches: slices.Clone(g.batches),
		containers: maps.Clone(g.containers), audio: slices.Clone(g.audio)}
}

// write sends b as one response starting at off, in writes of at most size bytes.
func (p *tapProbe) write(off int, b []byte, size int) {
	w := tapWriter(p.ref, int64(off), &p.sink)
	if tt, ok := w.(*tapTee); ok {
		p.tap = tt.tap
	}
	p.sent.Write(b)
	for len(b) > 0 {
		n, err := w.Write(b[:min(size, len(b))])
		if err != nil {
			p.t.Fatal(err)
		}
		b = b[n:]
	}
}

func (p *tapProbe) runs() int {
	p.tap.mu.Lock()
	defer p.tap.mu.Unlock()
	return p.tap.started
}

// finish waits until the tap is retired and all its runs have ended, then checks what the player got.
func (p *tapProbe) finish() {
	p.t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		taps.Lock()
		held := taps.m[trackKey(p.ref)] != nil
		taps.Unlock()
		p.tap.mu.Lock()
		live := p.tap.live
		p.tap.mu.Unlock()
		if !held && live == 0 {
			break
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("tap never finished: held %v, %d runs", held, live)
		}
		time.Sleep(10 * time.Millisecond)
	}
	p.collect()
	if !bytes.Equal(p.sent.Bytes(), p.sink.Bytes()) {
		p.t.Fatalf("player got %d bytes, not the %d written", p.sink.Len(), p.sent.Len())
	}
}

func (p *tapProbe) wantLoudest(second int, hz float64) {
	p.t.Helper()
	v := p.vectors[second]
	if v == nil {
		p.t.Fatalf("second %d not measured (%v)", second, p.seconds)
	}
	if got := slices.Index(v[:measureBands], slices.Max(v[:measureBands])); got != measureBandOf(hz) {
		p.t.Fatalf("second %d: loudest band %d, want %d (%v Hz)", second, got, measureBandOf(hz), hz)
	}
}

// wantWhole: seconds 0..58 at least, each exactly once, in order.
func (p *tapProbe) wantWhole() {
	p.t.Helper()
	if len(p.seconds) < 59 {
		p.t.Fatalf("seconds %v", p.seconds)
	}
	for i, s := range p.seconds {
		if s != i {
			p.t.Fatalf("seconds %v", p.seconds)
		}
	}
}

// wantResumed: a start of 12 s at most, then the second half of the episode, on the right seconds.
func (p *tapProbe) wantResumed() {
	p.t.Helper()
	late := 0
	for i, s := range p.seconds {
		if i > 0 && s <= p.seconds[i-1] {
			p.t.Fatalf("seconds %v", p.seconds)
		}
		if s > 12 && s < 28 {
			p.t.Fatalf("second %d was not played (%v)", s, p.seconds)
		}
		if s >= 32 {
			late++
			p.wantLoudest(s, 1760)
		}
	}
	if late < 26 {
		p.t.Fatalf("seconds %v", p.seconds)
	}
	if len(p.audio) != 1 {
		p.t.Fatalf("audio %d times, once expected (the first run)", len(p.audio))
	}
}

var clusterID = []byte{0x1F, 0x43, 0xB6, 0x75}

// clusterAfter is the position of the first Cluster found from off on.
func clusterAfter(t *testing.T, data []byte, off int) int {
	t.Helper()
	i := bytes.Index(data[off:], clusterID)
	if i < 0 {
		t.Fatal("no cluster")
	}
	return off + i
}

// Played from the start: one vector per second, in order, in batches, and OnAudio still fires.
func TestTapMeasuresFromStart(t *testing.T) {
	data := makeEpisode(t, "mkv")
	p := newTapProbe(t, 100_000)
	p.write(0, data, 32<<10)
	p.finish()
	p.wantWhole()
	p.wantLoudest(10, 440)
	p.wantLoudest(45, 1760)
	if len(p.containers) != 1 || !p.containers["mkv"] {
		t.Fatalf("containers %v", p.containers)
	}
	for i, n := range p.batches {
		if n > measureBatch || n == 0 || i < len(p.batches)-1 && n != measureBatch {
			t.Fatalf("batches %v", p.batches)
		}
	}
	if len(p.audio) != 1 || math.Abs(p.audio[0].Heard-60) > 1.5 {
		t.Fatalf("audio %d times", len(p.audio))
	}
}

// Header read from 0, then a jump to the middle: the measures land on the right seconds, whether the bytes start on a
// Cluster or anywhere, and whatever the size of the writes.
func TestTapFollowsResumeInMatroska(t *testing.T) {
	data := makeEpisode(t, "mkv")
	mid := clusterAfter(t, data, len(data)/2)
	for name, c := range map[string]struct{ mid, size int }{
		"cluster":     {mid, 32 << 10},
		"any byte":    {mid + 1234, 32 << 10},
		"tiny header": {mid, 0}, // the start written three bytes at a time
	} {
		t.Run(name, func(t *testing.T) {
			p := newTapProbe(t, 100_000)
			first := len(data) / 6
			if c.size == 0 {
				first = clusterAfter(t, data, 0) + 6
				c.size = 32 << 10
				w := tapWriter(p.ref, 0, &p.sink)
				for i := 0; i < first; i += 3 {
					b := data[i:min(i+3, first)]
					p.sent.Write(b)
					_, _ = w.Write(b)
				}
			} else {
				p.write(0, data[:first], c.size)
			}
			p.write(c.mid, data[c.mid:], c.size)
			p.finish()
			if got := p.runs(); got != 2 {
				t.Fatalf("%d runs", got)
			}
			p.wantResumed()
		})
	}
}

func TestTapSkipsResumeOutsideMatroska(t *testing.T) {
	data := makeEpisode(t, "mp4")
	p := newTapProbe(t, 100_000)
	p.write(0, data[:len(data)/6], 32<<10)
	p.write(len(data)/2, data[len(data)/2:], 32<<10)
	p.finish()
	if got := p.runs(); got != 1 {
		t.Fatalf("%d runs", got)
	}
	if p.containers["mkv"] {
		t.Fatal("an MP4 taken for a Matroska file")
	}
	for _, s := range p.seconds {
		if s >= 20 {
			t.Fatalf("seconds %v", p.seconds)
		}
	}
}

func TestTapIgnoresShortExcursions(t *testing.T) {
	data := makeEpisode(t, "mkv")
	p := newTapProbe(t, 100_000)
	cut := len(data) / 3
	p.write(0, data[:cut], 32<<10)
	for range 20 { // many short jumps never add up to a run
		p.write(len(data)-10_000, data[len(data)-10_000:], 32<<10)
	}
	p.write(cut-5000, data[cut-5000:], 32<<10)
	p.finish()
	p.wantWhole()
	if got := p.runs(); got != 1 {
		t.Fatalf("%d runs", got)
	}
}

func TestTapDropsOversizedHeader(t *testing.T) {
	data := makeEpisode(t, "mkv")
	p := newTapProbe(t, 100_000)
	tapHeaderMax = 100
	mid := clusterAfter(t, data, len(data)/2)
	p.write(0, data[:len(data)/6], 32<<10)
	p.write(mid, data[mid:], 32<<10)
	p.finish()
	if got := p.runs(); got != 1 {
		t.Fatalf("%d runs", got)
	}
	for _, s := range p.seconds {
		if s >= 20 {
			t.Fatalf("seconds %v", p.seconds)
		}
	}
}

// Back to the first byte while a resumed run is active: the file is heard from its start again, OnAudio included.
func TestTapRestartsFromStartAfterResume(t *testing.T) {
	data := makeEpisode(t, "mkv")
	p := newTapProbe(t, 100_000)
	mid := clusterAfter(t, data, len(data)/2)
	p.write(0, data[:len(data)/6], 32<<10)
	p.write(mid, data[mid:], 32<<10)
	// The first run must have ended: at most one run may wait for another.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		p.tap.mu.Lock()
		live := p.tap.live
		p.tap.mu.Unlock()
		if live < 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("first run never ended")
		}
	}
	p.write(0, data, 32<<10)
	p.finish()
	if len(p.audio) == 0 || math.Abs(p.audio[len(p.audio)-1].Heard-60) > 1.5 {
		t.Fatalf("audio %d times", len(p.audio))
	}
}

// hold makes the next run of the tap wait, as behind an ffmpeg that does not end, until the function returned is
// called: its queue is not read. No run may be live.
func (p *tapProbe) hold() (release func()) {
	if p.tap == nil {
		p.tap = tapWriter(p.ref, 0, &p.sink).(*tapTee).tap
	}
	before := &tapRun{decoded: make(chan struct{}), finished: make(chan struct{})}
	close(before.finished)
	p.tap.mu.Lock()
	defer p.tap.mu.Unlock()
	p.tap.last = before
	return sync.OnceFunc(func() { close(before.decoded) })
}

// The network brings a few kB at a time: what waits for ffmpeg is bounded by its size, not by the number of writes.
func TestTapQueuesSmallWrites(t *testing.T) {
	data := makeEpisode(t, "mkv")
	p := newTapProbe(t, 100_000)
	release := p.hold() // ffmpeg slow to start
	defer release()
	p.write(0, data, 1400)
	p.tap.mu.Lock()
	overflows := p.tap.overflows
	p.tap.mu.Unlock()
	release()
	p.finish()
	if overflows != 0 {
		t.Fatalf("%d overflows with %d kB waiting", overflows, len(data)>>10)
	}
	if len(p.audio) != 1 || math.Abs(p.audio[0].Heard-60) > 1.5 {
		t.Fatalf("audio %+v", len(p.audio))
	}
}

// A listener that hangs (ffmpeg not read, queue full) never holds the player back, and the tap recovers its runs.
func TestTapNeverHoldsPlaybackBack(t *testing.T) {
	data := makeEpisode(t, "mkv")
	p := newTapProbe(t, 100_000)
	tapChunkMax = 200 // small queues, so that they overflow
	release := p.hold()
	defer release()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 5 {
			p.write(0, data, 200)
		}
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("playback held back")
	}
	p.tap.mu.Lock()
	live, overflows := p.tap.live, p.tap.overflows
	p.tap.mu.Unlock()
	release()
	if overflows == 0 {
		t.Fatal("no queue overflowed: nothing was tested")
	}
	if live > 2 {
		t.Fatalf("%d runs at once", live)
	}
	p.finish()
}

// overflow plays from off on while ffmpeg does not follow, until its queue is full; it returns where playback is.
func (p *tapProbe) overflow(off int) int {
	release := p.hold()
	defer release()
	p.write(off, make([]byte, tapRunCommit), 32<<10)
	off += tapRunCommit
	p.write(off, make([]byte, tapChunkMax*(tapQueue+50)), tapChunkMax)
	return off + tapChunkMax*(tapQueue+50)
}

// ffmpeg cannot keep up: after tapOverflowMax times the tap lets go, until the file is played from its start again.
func TestTapLetsGoAfterOverflows(t *testing.T) {
	data := makeEpisode(t, "mkv")
	p := newTapProbe(t, 50_000)
	tapIdle, tapKeep = 5*time.Second, time.Minute // the runs end by their queue, not by a pause
	tapChunkMax = 200
	mid := clusterAfter(t, data, len(data)/2)
	release := p.hold()
	p.write(0, data[:110_000], 200) // the header is known, and the first queue overflows
	release()
	p.waitRunsEnded()
	off := 1_000_000
	for range 5 {
		off = p.overflow(off)
		p.waitRunsEnded()
	}
	if got := p.runs(); got != tapOverflowMax {
		t.Fatalf("%d runs, %d expected", got, tapOverflowMax)
	}
	p.tap.mu.Lock()
	asides := len(p.tap.asides)
	p.tap.mu.Unlock()
	if asides != 0 {
		t.Fatalf("%d asides kept by a tap that follows nothing", asides)
	}
	p.forget()
	tapIdle, tapChunkMax = 500*time.Millisecond, 64<<10
	p.write(0, data[:len(data)/6], 32<<10)
	p.write(mid, data[mid:], 32<<10)
	p.finishNow()
	if got := p.runs(); got != tapOverflowMax+2 {
		t.Fatalf("%d runs after playing from the start again", got)
	}
	p.wantResumed()
}

// A long resumed run without a sound: ffmpeg cannot read this file from its middle, no other resume is followed. A
// short one says nothing.
func TestTapDeafAfterLongSilentRun(t *testing.T) {
	data := makeEpisode(t, "mkv")
	mid := clusterAfter(t, data, len(data)/2)
	for name, c := range map[string]struct{ silent, runs int }{
		"long":     {(tapSilentMax + 1) * 20_000, 2},
		"short":    {2 * 20_000, 3},
		"4K start": {12 * 20_000, 3}, // 24 MB with the real tapRunCommit
	} {
		t.Run(name, func(t *testing.T) {
			p := newTapProbe(t, 20_000)
			tapKeep = time.Minute
			p.write(0, data[:len(data)/6], 32<<10)
			p.write(2_000_000, make([]byte, c.silent), 10_000)
			p.waitRunsEnded()
			p.write(mid, data[mid:], 32<<10)
			p.finishNow()
			if got := p.runs(); got != c.runs {
				t.Fatalf("%d runs, %d expected", got, c.runs)
			}
		})
	}
}

// Measures slow to be kept (a busy database) do not hold ffmpeg: OnAudio hears everything, without waiting for them.
func TestTapSlowMeasuresDoNotShortenAudio(t *testing.T) {
	data := makeEpisode(t, "mkv")
	p := newTapProbe(t, 100_000)
	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	defer free()
	given := OnMeasures
	OnMeasures = func(r source.Ref, container string, from int, v []byte) {
		<-release
		given(r, container, from, v)
	}
	heard := make(chan EpisodeAudio, 1)
	OnAudio = func(_ source.Ref, a EpisodeAudio) { heard <- a }
	p.write(0, data, 32<<10)
	select {
	case a := <-heard:
		if math.Abs(a.Heard-60) > 1.5 {
			t.Fatalf("heard %.1f s of 60", a.Heard)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("OnAudio waits for the measures")
	}
	free()
	p.finish()
	p.wantWhole()
}

// Measures that nobody takes are dropped, never waited for.
func TestRunMeasuresDropsWhenFull(t *testing.T) {
	r := &tapRun{batches: make(chan tapBatch, 1), onMeasures: func(source.Ref, string, int, []byte) {}}
	tp := &tap{}
	ms := tp.newRunMeasures(r, newTapStderr())
	for second := range 3 * measureBatch {
		ms.add(second, make([]byte, MeasureSize))
	}
	if b := <-r.batches; b.from != 0 || len(b.vectors) != measureBatch*MeasureSize || ms.dropped != 2 {
		t.Fatalf("batch from %d of %d bytes, %d dropped", b.from, len(b.vectors), ms.dropped)
	}
}

// Audio that starts after the pictures, in a file that may itself start late: played from its start or resumed, the same
// seconds carry the same sound, counted from the start of the file.
func TestTapMeasuresDelayedAudio(t *testing.T) {
	for name, start := range map[string]float64{"file at 0": 0, "file at 3 s": 3} {
		t.Run(name, func(t *testing.T) {
			data := makeEpisodeWith(t, "mkv", 1.5, start)
			whole := newTapProbe(t, 100_000)
			whole.write(0, data, 32<<10)
			whole.finish()
			if whole.seconds[0] != 2 { // the sound starts at 1.5 s
				t.Fatalf("seconds %v", whole.seconds)
			}
			whole.wantLoudest(30, 440) // the tone changes at 31.5 s
			whole.wantLoudest(32, 1760)
			if a := whole.audio[0]; math.Abs(a.Heard-60) > 0.5 || a.TailStart != 0 {
				t.Fatalf("heard %v s, tail at %v", a.Heard, a.TailStart)
			}
			p := newTapProbe(t, 100_000)
			mid := clusterAfter(t, data, len(data)/3)
			p.write(0, data[:len(data)/8], 32<<10)
			p.write(mid, data[mid:], 32<<10)
			p.finish()
			if got := p.runs(); got != 2 {
				t.Fatalf("%d runs", got)
			}
			p.wantLoudest(30, 440)
			p.wantLoudest(32, 1760)
			if a, b := p.seconds[len(p.seconds)-1], whole.seconds[len(whole.seconds)-1]; a < b-1 || a > b {
				t.Fatalf("last second %d resumed, %d from the start", a, b)
			}
		})
	}
}

// The learning reads (relay with ffmpeg or ffprobe as its client) are not viewings: heard from byte 0 as before, but
// nothing measured, no resume followed, no tap kept.
func TestTapBackgroundReads(t *testing.T) {
	data := makeEpisode(t, "mkv")
	p := newTapProbe(t, 100_000)
	tapKeep = time.Hour
	src := &fakeDirect{data: string(data)}
	player := New()
	if _, _, err := player.ListenPart(context.Background(), src, p.ref, 0, 60, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := player.ListenPart(context.Background(), src, p.ref, 40, 10, false); err != nil {
		t.Fatal(err)
	}
	if _, err := player.ProbeFile(context.Background(), src, p.ref); err != nil {
		t.Fatal(err)
	}
	if _, _, err := player.ProbeQuality(context.Background(), src, p.ref); err != nil {
		t.Fatal(err)
	}
	heard := map[*tap]bool{} // one, or more if the reads are far apart (a slow machine)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		taps.Lock()
		kept := 0
		for _, tp := range taps.m {
			if tp.t == p.ref {
				kept++
				heard[tp] = true
			}
		}
		taps.Unlock()
		if kept == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("tap kept after a background read")
		}
	}
	for p.tap = range heard {
		p.collect()
		if got := p.runs(); got != 1 {
			t.Fatalf("%d runs", got)
		}
	}
	if len(p.seconds) != 0 {
		t.Fatalf("%d seconds measured", len(p.seconds))
	}
	if !slices.ContainsFunc(p.audio, func(a EpisodeAudio) bool { return math.Abs(a.Heard-60) < 1.5 }) {
		t.Fatalf("audio %d times, never whole", len(p.audio))
	}
}

// A background read neither feeds nor disturbs the tap of a viewing, before, during or after it.
func TestTapBackgroundBesideViewing(t *testing.T) {
	data := makeEpisode(t, "mkv")
	p := newTapProbe(t, 100_000)
	var sink bytes.Buffer
	w := tapFor(p.ref, 0, &sink, true)
	_, _ = w.Write(data[:50_000])
	defer waitFollows(t, w.(*tapTee).tap) // its ffmpeg ends within tapIdle
	p.write(0, data[:200_000], 32<<10)
	if w := tapFor(p.ref, 0, &sink, true); w != io.Writer(&sink) {
		t.Fatal("an episode being watched heard twice")
	}
	p.write(200_000, data[200_000:], 32<<10)
	p.finish()
	p.wantWhole()
	if sink.Len() != 50_000 {
		t.Fatalf("background client got %d bytes", sink.Len())
	}
}

// makeLayoutChanges: 61.8 s of AC3 in Matroska, six pieces of 10.3 s in stereo then 5.1 in turn; 440 Hz, 1760 Hz in the
// last piece.
func makeLayoutChanges(t *testing.T) []byte {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg absent")
	}
	var pieces bytes.Buffer
	for i := range 6 {
		hz, layout := 440, []string{"stereo", "5.1"}[i%2]
		if i == 5 {
			hz = 1760
		}
		out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=%d:duration=10.3:sample_rate=48000", hz),
			"-af", "aformat=channel_layouts="+layout, "-c:a", "ac3", "-f", "ac3", "pipe:1").Output()
		if err != nil {
			t.Skipf("test file not made: %v", err)
		}
		pieces.Write(out)
	}
	file := filepath.Join(t.TempDir(), "layout.mkv")
	mux := exec.Command("ffmpeg", "-loglevel", "error", "-f", "ac3", "-i", "pipe:0", "-c", "copy", file)
	mux.Stdin = &pieces
	if out, err := mux.CombinedOutput(); err != nil {
		t.Skipf("test file not made: %v %s", err, out)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The number of channels changes inside the file (a stereo logo, then the episode in 5.1): nothing is lost on the way.
func TestTapHearsThroughLayoutChanges(t *testing.T) {
	data := makeLayoutChanges(t)
	p := newTapProbe(t, 100_000)
	p.write(0, data, 32<<10)
	p.finish()
	if len(p.audio) != 1 {
		t.Fatalf("audio %d times", len(p.audio))
	}
	if math.Abs(p.audio[0].Heard-61.8) > 0.3 {
		t.Fatalf("heard %.1f s of 61.8", p.audio[0].Heard)
	}
	p.wantLoudest(50, 440) // the tone changes at 51.5 s, after five changes of layout
	p.wantLoudest(52, 1760)
}

// ffmpeg gone by itself: the tap follows no resume any more, and keeps nothing set aside.
func TestTapReleasesAsidesWhenFFmpegDies(t *testing.T) {
	data := makeEpisode(t, "mkv")
	p := newTapProbe(t, 100_000)
	tapIdle, tapKeep = time.Minute, time.Minute // no pause here
	release := p.hold()
	defer release()
	p.write(0, data[:len(data)/6], 32<<10)
	mid := clusterAfter(t, data, len(data)/2)
	p.write(mid, data[mid:mid+50_000], 32<<10)
	t.Setenv("PATH", "") // no ffmpeg: it ends before the bytes do
	release()
	p.waitRunsEnded()
	p.tap.mu.Lock()
	deaf, asides := p.tap.deaf, len(p.tap.asides)
	p.tap.mu.Unlock()
	if !deaf || asides != 0 {
		t.Fatalf("deaf %v, %d asides kept", deaf, asides)
	}
	p.finishNow()
}

// The filter of the tap changes no sample, and says where the audio starts once (not once per frame of the file).
func TestTapFilterKeepsSamples(t *testing.T) {
	data := makeEpisode(t, "mkv")
	decode := func(filter ...string) (pcm []byte, lines int) {
		args := append([]string{"-hide_banner", "-nostats", "-i", "pipe:0", "-map", "0:a:0"}, filter...)
		cmd := exec.Command("ffmpeg", append(args, "-ac", "1", "-ar", "8000", "-f", "s16le", "pipe:1")...)
		var out, messages bytes.Buffer
		cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(data), &out, &messages
		if err := cmd.Run(); err != nil {
			t.Fatalf("%v %s", err, messages.String())
		}
		return out.Bytes(), strings.Count(messages.String(), " pts_time:")
	}
	plain, _ := decode()
	pcm, lines := decode("-af", tapFilter)
	if len(plain) == 0 || !bytes.Equal(pcm, plain) {
		t.Fatalf("%d bytes with the filter, %d without, not the same", len(pcm), len(plain))
	}
	if lines != 1 {
		t.Fatalf("%d position lines", lines)
	}
}

func TestParseFileStart(t *testing.T) {
	for head, want := range map[string]float64{
		"Input #0, matroska,webm, from 'pipe:0':\n  Duration: N/A, start: 1.500000, bitrate: N/A\n":       1.5,
		"  Metadata:\n    title : Duration: x, start: 9\n  Duration: 00:01:00.02, start: -0.021000, bitr": -0.021,
	} {
		if got, ok := parseFileStart(head); !ok || got != want {
			t.Fatalf("%q: %v %v", head, got, ok)
		}
	}
	if _, ok := parseFileStart("  Duration: N/A, bitrate: N/A\n"); ok {
		t.Fatal("start found where there is none")
	}
}

// The first position is found whatever the way ffmpeg's output is cut, and nothing is kept after it.
func TestTapStderrKeepsHeadAndFirstPosition(t *testing.T) {
	text := "Input #0\n    title : pts_time:3\n" + strings.Repeat("x", 100<<10) +
		"\n[Parsed_ashowinfo_2 @ 0x1] n:0 pts:1 pts_time:NOPTS fmt\n[Parsed_ashowinfo_2 @ 0x1] n:1 pts:1488 pts_time:30.999 fmt\n"
	for _, size := range []int{1, 7, len(text)} {
		h := newTapStderr()
		for i := 0; i < len(text); i += size {
			_, _ = h.Write([]byte(text[i:min(i+size, len(text))]))
		}
		if at, ok := h.position(); !ok || at != 30.999 {
			t.Fatalf("writes of %d: position %v %v", size, at, ok)
		}
		n := len(h.String())
		_, _ = h.Write([]byte(text))
		if len(h.String()) != n || !strings.HasPrefix(h.String(), "Input #0") {
			t.Fatalf("writes of %d: head of %d then %d bytes", size, n, len(h.String()))
		}
	}
}

// waitRunsEnded waits until no run is left, the tap itself being kept.
func (p *tapProbe) waitRunsEnded() {
	p.t.Helper()
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		p.tap.mu.Lock()
		live, retired := p.tap.live, p.tap.retired
		p.tap.mu.Unlock()
		if retired {
			p.t.Fatal("tap retired while it should be kept")
		}
		if live == 0 {
			p.collect()
			return
		}
		if time.Now().After(deadline) {
			p.t.Fatal("run never ended")
		}
	}
}

// finishNow is finish without waiting for tapKeep: the runs end by themselves, then the tap is retired.
func (p *tapProbe) finishNow() {
	p.t.Helper()
	p.waitRunsEnded()
	p.tap.mu.Lock()
	p.tap.used = time.Time{}
	p.tap.mu.Unlock()
	p.tap.retire()
	p.finish()
}

// A pause longer than tapIdle ends the run, not the tap: the same response going on is heard again.
func TestTapFollowsPlaybackAfterPause(t *testing.T) {
	data := makeEpisode(t, "mkv")
	p := newTapProbe(t, 100_000)
	tapIdle, tapKeep = 200*time.Millisecond, 3*time.Second
	cut := len(data) / 2
	w := tapWriter(p.ref, 0, &p.sink)
	p.tap = w.(*tapTee).tap
	p.sent.Write(data)
	_, _ = w.Write(data[:cut])
	p.waitRunsEnded()
	if len(p.audio) != 1 {
		t.Fatalf("audio %d times after the pause", len(p.audio))
	}
	before := len(p.seconds)
	_, _ = w.Write(data[cut:])
	p.finish()
	if got := p.runs(); got != 2 {
		t.Fatalf("%d runs", got)
	}
	if len(p.seconds) < before+20 {
		t.Fatalf("seconds %v", p.seconds)
	}
	for _, s := range p.seconds[before:] {
		if s < before {
			t.Fatalf("second %d given again (%v)", s, p.seconds)
		}
	}
	for s := 35; s < 59; s++ {
		p.wantLoudest(s, 1760)
	}
	if len(p.audio) != 1 {
		t.Fatalf("a resumed run gave its audio")
	}
}

// The end of an idle run releases what was set aside, except a replay from byte 0 that waits for its turn; playback going
// on after the pause is still followed.
func TestTapReleasesAsidesWhenIdle(t *testing.T) {
	data := makeEpisode(t, "mkv")
	p := newTapProbe(t, 100_000)
	tapKeep = time.Minute
	mid := clusterAfter(t, data, len(data)/2)
	p.write(0, data[:len(data)/6], 32<<10)
	p.write(mid, data[mid:mid+50_000], 32<<10) // a jump, then a pause
	p.tap.mu.Lock()
	before := len(p.tap.asides)
	p.tap.asides = append(p.tap.asides, &tapAside{off: 0, b: data[:1000]})
	p.tap.mu.Unlock()
	if before != 1 {
		t.Fatalf("%d asides before the pause", before)
	}
	p.waitRunsEnded()
	p.tap.mu.Lock()
	left := slices.Clone(p.tap.asides)
	p.tap.mu.Unlock()
	if len(left) != 1 || left[0].off != 0 {
		t.Fatalf("%d asides after the pause", len(left))
	}
	p.write(mid+50_000, data[mid+50_000:], 32<<10)
	p.finishNow()
	if got := p.runs(); got != 2 {
		t.Fatalf("%d runs", got)
	}
	p.wantLoudest(45, 1760)
}

// Played again from its first byte while the tap is kept without a run: heard whole, OnAudio included.
func TestTapReplayedWhileKept(t *testing.T) {
	data := makeEpisode(t, "mkv")
	p := newTapProbe(t, 100_000)
	tapIdle, tapKeep = 200*time.Millisecond, 3*time.Second
	p.write(0, data[:len(data)/6], 32<<10)
	first := p.tap
	p.waitRunsEnded()
	p.forget()
	p.write(0, data, 32<<10)
	if p.tap != first {
		t.Fatal("the kept tap was not used")
	}
	p.finish()
	p.wantWhole()
	if len(p.audio) != 1 || math.Abs(p.audio[0].Heard-60) > 1.5 {
		t.Fatalf("audio %d times", len(p.audio))
	}
}

// A SeekHead that lists a Cluster holds its ID as a SeekID: the header does not end there.
func TestTapHeaderSkipsClusterSeekID(t *testing.T) {
	header := slices.Concat(matroskaMagic, []byte("head"), []byte{0x53, 0xAB, 0x84}, clusterID, []byte("seek position"),
		[]byte{0x53, 0xAB, 0x84}, clusterID, []byte("tracks"))
	file := slices.Concat(header, clusterID, []byte("audio"), clusterID)
	for size := 1; size <= len(file); size++ {
		tp := &tap{}
		for i := 0; i < len(file); i += size {
			tp.headerLocked(int64(i), file[i:min(i+size, len(file))])
		}
		if !tp.headerDone || !tp.matroska || !bytes.Equal(tp.header, header) {
			t.Fatalf("writes of %d: done %v, header %q", size, tp.headerDone, tp.header)
		}
	}
}

// A player that asks for successive closed ranges (iOS), each a response of its own and too short to say that playback
// has moved: together they do. Reads of the end of the file in between change nothing.
func TestTapFollowsResumeByRanges(t *testing.T) {
	data := makeEpisode(t, "mkv")
	mid := clusterAfter(t, data, len(data)/2)
	for name, between := range map[string]int{"alone": 0, "index read in between": 5000} {
		t.Run(name, func(t *testing.T) {
			p := newTapProbe(t, 100_000)
			p.write(0, data[:len(data)/6], 32<<10)
			for off := mid; off < len(data); off += 20_000 {
				p.write(off, data[off:min(off+20_000, len(data))], 32<<10)
				if between > 0 {
					p.write(len(data)-between, data[len(data)-between:], 32<<10)
				}
			}
			p.finish()
			if got := p.runs(); got != 2 {
				t.Fatalf("%d runs", got)
			}
			p.wantResumed()
		})
	}
}

// Played again from byte 0 while two runs are live: what is set aside waits for its turn, and the file is heard whole.
func TestTapReplayWaitsForLiveRuns(t *testing.T) {
	data := makeEpisode(t, "mkv")
	p := newTapProbe(t, 100_000)
	tapIdle, tapKeep = 5*time.Second, 5*time.Second // no pause here, even on a slow machine
	release := p.hold()
	defer release()
	mid := clusterAfter(t, data, len(data)/2)
	p.write(0, data[:len(data)/6], 32<<10)
	p.write(mid, data[mid:mid+200_000], 32<<10)
	w := tapWriter(p.ref, 0, &p.sink)
	p.sent.Write(data)
	_, _ = w.Write(data[:150_000])
	_, _ = w.Write(data[150_000:300_000])
	p.tap.mu.Lock()
	live := p.tap.live
	p.tap.mu.Unlock()
	release()
	if live != 2 {
		t.Fatalf("%d live runs", live)
	}
	for deadline := time.Now().Add(time.Minute); live == 2; time.Sleep(5 * time.Millisecond) {
		p.tap.mu.Lock()
		live = p.tap.live
		p.tap.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("first run never ended")
		}
	}
	_, _ = w.Write(data[300_000:])
	p.finish()
	if len(p.audio) != 2 || math.Abs(p.audio[1].Heard-60) > 1.5 {
		t.Fatalf("audio %d times", len(p.audio))
	}
}

// The timer of the tap may fire just as the tap is used again: it is then kept.
func TestTapUsedAgainIsNotRetired(t *testing.T) {
	p := newTapProbe(t, 100_000)
	tapKeep = 300 * time.Millisecond
	p.tap = tapWriter(p.ref, 0, &p.sink).(*tapTee).tap
	p.tap.retire() // the late timer
	if !p.tap.touch() {
		t.Fatal("tap retired although just used")
	}
	p.finish() // it still goes in the end
}

// Bytes set aside at several places neither mix nor reset one another, and stay bounded whatever the responses.
func TestTapAsides(t *testing.T) {
	newTapProbe(t, 1000) // sets the limits and OnMeasures
	file := make([]byte, 100_000)
	for i := range file {
		file[i] = byte(i * 7 / 5)
	}
	tp := &tap{header: matroskaMagic, headerDone: true, matroska: true}
	tp.mu.Lock()
	defer tp.mu.Unlock()
	take := func(off, n int) {
		if got := tp.asideLocked(int64(off), file[off:off+n]); got != int64(n) {
			t.Fatalf("%d bytes taken of %d", got, n)
		}
	}
	for i := range 9 { // two responses in turn, each reading its last 20 bytes again
		take(10_000+80*i, 100)
		take(50_000+80*i, 100)
	}
	if len(tp.asides) != 2 {
		t.Fatalf("%d asides", len(tp.asides))
	}
	for _, a := range tp.asides {
		if len(a.b) != 740 || !bytes.Equal(a.b, file[a.off:a.end()]) {
			t.Fatalf("aside at %d: %d bytes", a.off, len(a.b))
		}
	}
	for i := range 50 { // isolated reads: the least recently fed go first
		take(60_000+600*i, 500)
		take(10_740, 0)
	}
	if len(tp.asides) != tapAsideMax || tp.started != 0 {
		t.Fatalf("%d asides, %d runs", len(tp.asides), tp.started)
	}
	if !slices.ContainsFunc(tp.asides, func(a *tapAside) bool { return a.off == 10_000 }) {
		t.Fatal("the place fed all along was dropped")
	}
}
