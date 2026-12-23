package play

import "math"

// Audio measures: for every whole second of an episode, one small vector says how loud each of 24 bands was and how
// much it moved. Music, speech and silence give different vectors, which is what finding credits needs. Schema 1:
//
//	0-23   mean over the second of each band's log energy      -100 dB..0 dB on 0..255
//	24-47  standard deviation of each band's log energy        0..25.5 dB on 0..255
//	48     RMS level                                           -100 dB..0 dB on 0..255
//	49     mean spectral flux (band rises between two frames)  0..25.5 dB on 0..255
//	50     share of frames under -50 dB                        none..all on 0..255
//
// 0 dB is 16-bit full scale: for the bands (0-47) that of a sine, for the level and the silence (48, 50) that of a
// square, a full-scale sine reading -3 dB there. Frames are those of the fingerprint (fpWindow, fpStep); a frame belongs
// to the second its first sample falls in.

const (
	// MeasureSchema versions the content of a vector: it changes with anything that changes the bytes.
	MeasureSchema = 1
	// MeasureSize is the length of a vector in bytes.
	MeasureSize  = 51
	measureBands = 24

	measureFloor   = -100.0 // dB: quieter is the same as silent, and log(0) never happens
	measureSilence = -50.0  // dB: a frame under it counts as silent
	measureFull    = 32767.0
	// Energy of the positive FFT bins of a full-scale sine under a Hann window (A²N²·3/32): the 0 dB of the bands.
	measureRef = measureFull * measureFull * fpWindow * fpWindow * 3 / 32
)

// measureEdges are the FFT bins delimiting the bands, logarithmically spaced between 100 and 3800 Hz.
var measureEdges = func() (e [measureBands + 1]int) {
	for b := range e {
		hz := 100 * math.Pow(3800.0/100, float64(b)/measureBands)
		e[b] = int(hz * fpWindow / tapRate)
	}
	return e
}()

// measureBandOf is the band holding a frequency (the first or last one outside 100-3800 Hz).
func measureBandOf(hz float64) int {
	bin := int(hz * fpWindow / tapRate)
	b := 0
	for b < measureBands-1 && bin >= measureEdges[b+1] {
		b++
	}
	return b
}

type measurer struct {
	pending []float64 // samples not yet in a full window
	pos     int       // position in the episode of pending[0], in samples
	first   int       // first second heard from its beginning
	emit    func(second int, v []byte)
	hann    []float64
	re, im  []float64

	prev     [measureBands]float64 // band levels of the previous frame, in dB
	havePrev bool

	// Sums over the frames of the current second.
	frames, fluxes, silent int
	sum, squares           [measureBands]float64
	power, flux            float64
}

// newMeasurer measures a run of samples whose first one is at start seconds in the episode. emit is called once per
// whole second with a vector it may keep.
func newMeasurer(start float64, emit func(second int, v []byte)) *measurer {
	pos := int(math.Round(start * tapRate))
	m := &measurer{pos: pos, first: (pos + tapRate - 1) / tapRate, emit: emit, hann: make([]float64, fpWindow),
		re: make([]float64, fpWindow), im: make([]float64, fpWindow)}
	for i := range m.hann {
		m.hann[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/(fpWindow-1))
	}
	return m
}

func (m *measurer) push(s []float64) {
	m.pending = append(m.pending, s...)
	for len(m.pending) >= fpWindow {
		m.frame(m.pending[:fpWindow])
		m.pending = m.pending[fpStep:]
		second := m.pos / tapRate
		m.pos += fpStep
		if m.pos/tapRate != second {
			m.flush(second)
		}
	}
	// Keep the slice from growing: move the remaining samples to the front.
	if cap(m.pending) > 8*fpWindow {
		m.pending = append([]float64(nil), m.pending...)
	}
}

func (m *measurer) frame(w []float64) {
	power := 0.0
	for i, v := range w {
		power += v * v
		m.re[i], m.im[i] = v*m.hann[i], 0
	}
	power /= fpWindow
	fft(m.re, m.im)
	flux := 0.0
	for b := range measureBands {
		energy := 0.0
		for k := measureEdges[b]; k < max(measureEdges[b+1], measureEdges[b]+1); k++ {
			energy += m.re[k]*m.re[k] + m.im[k]*m.im[k]
		}
		db := decibels(energy / measureRef)
		m.sum[b] += db
		m.squares[b] += db * db
		flux += max(0, db-m.prev[b])
		m.prev[b] = db
	}
	if m.havePrev {
		m.flux += flux / measureBands
		m.fluxes++
	}
	m.havePrev = true
	m.power += power
	if decibels(power/(measureFull*measureFull)) < measureSilence {
		m.silent++
	}
	m.frames++
}

// flush emits the vector of the second whose last frame was just read, unless its beginning was not heard.
func (m *measurer) flush(second int) {
	if second >= m.first {
		v := make([]byte, MeasureSize)
		n := float64(m.frames)
		for b := range measureBands {
			mean := m.sum[b] / n
			v[b] = scale(mean, measureFloor, 0)
			v[measureBands+b] = scale(math.Sqrt(max(0, m.squares[b]/n-mean*mean)), 0, 25.5)
		}
		v[48] = scale(decibels(m.power/n/(measureFull*measureFull)), measureFloor, 0)
		v[49] = scale(m.flux/float64(max(1, m.fluxes)), 0, 25.5)
		v[50] = scale(float64(m.silent)/n, 0, 1)
		m.emit(second, v)
	}
	m.frames, m.fluxes, m.silent = 0, 0, 0
	m.sum, m.squares = [measureBands]float64{}, [measureBands]float64{}
	m.power, m.flux = 0, 0
}

// decibels of a power ratio, no lower than measureFloor.
func decibels(ratio float64) float64 {
	return max(measureFloor, 10*math.Log10(ratio))
}

// scale maps lo..hi on 0..255, clamped.
func scale(x, lo, hi float64) byte {
	return byte(math.Round(255 * min(1, max(0, (x-lo)/(hi-lo)))))
}
