package play

import (
	"math"
	"math/bits"
	"regexp"
	"strconv"
	"strings"
)

// Audio fingerprint (tickets #142 and #150): every FingerprintHop, one 32-bit value says, for 33 frequency bands
// between 300 and 2000 Hz, whether the energy difference between neighbouring bands rose or fell since the previous
// frame. The same music gives the same bits whatever its volume or codec; two episodes are compared by aligning their
// values (Common).

const (
	fpWindow = 1024 // samples at 8 kHz: 128 ms
	fpStep   = 512  // 64 ms
	fpBands  = 33
)

// FingerprintHop is the time between two fingerprint values, in seconds.
const FingerprintHop = float64(fpStep) / tapRate

type fingerprinter struct {
	pending  []float64 // samples not yet in a full window
	hann     []float64
	edges    []int // FFT bins delimiting the bands
	prev     []float64
	havePrev bool
	frames   int // values computed so far
	head     []uint32
	tail     []uint32 // ring of the last HeadSeconds
	tailPos  int
	re, im   []float64
}

func newFingerprinter() *fingerprinter {
	f := &fingerprinter{hann: make([]float64, fpWindow), prev: make([]float64, fpBands+1),
		re: make([]float64, fpWindow), im: make([]float64, fpWindow)}
	for i := range f.hann {
		f.hann[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/(fpWindow-1))
	}
	// 34 logarithmically spaced edges between 300 and 2000 Hz, as FFT bins.
	for b := 0; b <= fpBands; b++ {
		hz := 300 * math.Pow(2000.0/300, float64(b)/fpBands)
		f.edges = append(f.edges, int(hz*fpWindow/tapRate))
	}
	return f
}

func (f *fingerprinter) push(s []int16) {
	for _, v := range s {
		f.pending = append(f.pending, float64(v))
	}
	for len(f.pending) >= fpWindow {
		f.frame(f.pending[:fpWindow])
		f.pending = f.pending[fpStep:]
	}
	// Keep the slice from growing: move the remaining samples to the front.
	if cap(f.pending) > 8*fpWindow {
		f.pending = append([]float64(nil), f.pending...)
	}
}

func (f *fingerprinter) frame(w []float64) {
	for i, v := range w {
		f.re[i], f.im[i] = v*f.hann[i], 0
	}
	fft(f.re, f.im)
	energy := make([]float64, fpBands+1)
	for b := 0; b < fpBands; b++ {
		sum := 0.0
		for k := f.edges[b]; k < max(f.edges[b+1], f.edges[b]+1); k++ {
			sum += f.re[k]*f.re[k] + f.im[k]*f.im[k]
		}
		energy[b] = sum
	}
	var v uint32
	for b := 0; b < fpBands-1; b++ {
		d := (energy[b] - energy[b+1]) - (f.prev[b] - f.prev[b+1])
		if d > 0 {
			v |= 1 << b
		}
	}
	f.prev, f.havePrev = energy, true
	t := float64(f.frames) * FingerprintHop
	if t < HeadSeconds {
		f.head = append(f.head, v)
	}
	n := int(HeadSeconds / FingerprintHop)
	if len(f.tail) < n {
		f.tail = append(f.tail, v)
	} else {
		f.tail[f.tailPos] = v
		f.tailPos = (f.tailPos + 1) % n
	}
	f.frames++
}

func (f *fingerprinter) result() EpisodeAudio {
	tail := append(append([]uint32(nil), f.tail[f.tailPos:]...), f.tail[:f.tailPos]...)
	return EpisodeAudio{Head: f.head, Tail: tail, TailStart: float64(f.frames-len(tail)) * FingerprintHop,
		Heard: float64(f.frames) * FingerprintHop}
}

// fft: in-place radix-2 transform (len(re) a power of two).
func fft(re, im []float64) {
	n := len(re)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		ang := -2 * math.Pi / float64(size)
		wr, wi := math.Cos(ang), math.Sin(ang)
		for start := 0; start < n; start += size {
			cr, ci := 1.0, 0.0
			for k := 0; k < size/2; k++ {
				a, b := start+k, start+k+size/2
				tr := re[b]*cr - im[b]*ci
				ti := re[b]*ci + im[b]*cr
				re[b], im[b] = re[a]-tr, im[a]-ti
				re[a], im[a] = re[a]+tr, im[a]+ti
				cr, ci = cr*wr-ci*wi, cr*wi+ci*wr
			}
		}
	}
}

// Match is a stretch of audio two fingerprints share.
type Match struct {
	StartA, StartB float64 // seconds from the start of each fingerprint
	Length         float64 // seconds
}

const (
	matchWindow  = 32   // values (2 s) averaged to tell matching audio from different audio
	matchMaxBits = 0.35 // average share of differing bits below which two windows are the same audio (unrelated: 0.5)
	closeBits    = 10   // a value this close (differing bits) counts towards an alignment
	matchGap     = 48   // windows (3 s) of different audio a shared stretch may cross
)

// Common finds the longest stretch of audio a and b share, at least minSeconds long. Every offset between them is
// scored by the values that are close at that offset (a few hundred million bit counts for two ten-minute
// fingerprints, under a second); the stretch is then read along the best offsets, window by window.
func Common(a, b []uint32, minSeconds float64) (Match, bool) {
	if len(a) < matchWindow || len(b) < matchWindow {
		return Match{}, false
	}
	// score[d + len(b)]: values of a close to b at offset d (a[i] against b[i-d]).
	score := make([]int, len(a)+len(b))
	for d := -len(b) + 1; d < len(a); d++ {
		lo, hi := max(0, d), min(len(a), len(b)+d)
		n := 0
		for i := lo; i < hi; i++ {
			if bits.OnesCount32(a[i]^b[i-d]) <= closeBits {
				n++
			}
		}
		score[d+len(b)] = n
	}
	// The three best offsets (one value apart counting as the same alignment), each read in full.
	var m Match
	found := false
	tried := map[int]bool{}
	for k := 0; k < 3; k++ {
		best, bestScore := 0, -1
		for x, n := range score {
			d := x - len(b)
			if !tried[d] && n > bestScore {
				best, bestScore = d, n
			}
		}
		if bestScore < matchWindow {
			break
		}
		for _, d := range []int{best - 1, best, best + 1} {
			tried[d] = true
			if got, ok := along(a, b, d, minSeconds); ok && got.Length > m.Length {
				m, found = got, true
			}
		}
	}
	return m, found
}

// along reads a and b aligned with offset d (a[i] against b[i-d]) and returns the longest run of matching windows.
func along(a, b []uint32, d int, minSeconds float64) (Match, bool) {
	lo, hi := max(0, d), min(len(a), len(b)+d)
	if hi-lo < matchWindow {
		return Match{}, false
	}
	diff := make([]int, hi-lo)
	for i := lo; i < hi; i++ {
		diff[i-lo] = bits.OnesCount32(a[i] ^ b[i-d])
	}
	// ok[w]: the window starting at w is the same audio. A run may cross short gaps (a noisy second, a sound effect
	// over the music): up to matchGap windows.
	ok := make([]bool, len(diff)-matchWindow+1)
	sum := 0
	for _, x := range diff[:matchWindow] {
		sum += x
	}
	limit := int(math.Floor(matchMaxBits * 32 * matchWindow))
	for w := range ok {
		ok[w] = sum <= limit
		if w+matchWindow < len(diff) {
			sum += diff[w+matchWindow] - diff[w]
		}
	}
	bestStart, bestLen := 0, 0
	for w := 0; w < len(ok); {
		if !ok[w] {
			w++
			continue
		}
		start, last := w, w
		for x := w + 1; x < len(ok) && x-last <= matchGap+1; x++ {
			if ok[x] {
				last = x
			}
		}
		if n := last - start + matchWindow; n > bestLen {
			bestStart, bestLen = start, n
		}
		w = last + 1
	}
	// Window averages blur the edges by up to a window: they are tightened to the first and last close values.
	for bestLen > 0 && diff[bestStart] > closeBits {
		bestStart, bestLen = bestStart+1, bestLen-1
	}
	for bestLen > 0 && diff[bestStart+bestLen-1] > closeBits {
		bestLen--
	}
	m := Match{StartA: float64(lo+bestStart) * FingerprintHop, StartB: float64(lo+bestStart-d) * FingerprintHop,
		Length: float64(bestLen) * FingerprintHop}
	return m, bestLen > 0 && m.Length >= minSeconds
}

var (
	chapterLine = regexp.MustCompile(`Chapter #\d+:\d+: start (-?[\d.]+), end (-?[\d.]+)`)
	titleLine   = regexp.MustCompile(`^\s*title\s*:\s*(.*)$`)
)

// parseChapters reads the chapters of the first input in ffmpeg's description.
func parseChapters(stderr string) []Chapter {
	if i := strings.Index(stderr, "Output #"); i >= 0 {
		stderr = stderr[:i]
	}
	var out []Chapter
	inChapter := false
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimRight(line, "\r")
		if m := chapterLine.FindStringSubmatch(line); m != nil {
			start, _ := strconv.ParseFloat(m[1], 64)
			end, _ := strconv.ParseFloat(m[2], 64)
			out = append(out, Chapter{Start: start, End: end})
			inChapter = true
			continue
		}
		if strings.Contains(line, "Stream #") || strings.HasPrefix(strings.TrimSpace(line), "Input #") {
			inChapter = false
		}
		if inChapter && len(out) > 0 && out[len(out)-1].Title == "" {
			if m := titleLine.FindStringSubmatch(line); m != nil {
				out[len(out)-1].Title = strings.TrimSpace(m[1])
			}
		}
	}
	return out
}
