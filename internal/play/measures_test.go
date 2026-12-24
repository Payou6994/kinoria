package play

import (
	"bytes"
	"math"
	"math/rand"
	"slices"
	"testing"
)

// sine returns n samples at 8 kHz of a sine; amplitude 1 is 16-bit full scale.
func sine(hz, amplitude float64, n int) []float64 {
	s := make([]float64, n)
	for i := range s {
		s[i] = amplitude * 32767 * math.Sin(2*math.Pi*hz*float64(i)/tapRate)
	}
	return s
}

// 3 s of a 440 Hz sine at half scale, starting at second 0.
func TestMeasurerEmitsOneVectorPerSecond(t *testing.T) {
	var secs []int
	var vecs [][]byte
	m := newMeasurer(0, func(s int, v []byte) { secs = append(secs, s); vecs = append(vecs, v) })
	m.push(sine(440, 0.5, 3*tapRate+fpWindow))
	if !slices.Equal(secs, []int{0, 1, 2}) {
		t.Fatalf("seconds %v", secs)
	}
	for _, v := range vecs {
		if len(v) != MeasureSize {
			t.Fatalf("size %d", len(v))
		}
	}
	// The band holding 440 Hz is the loudest, and a steady tone has almost no deviation or flux.
	loud := slices.Index(vecs[1][:measureBands], slices.Max(vecs[1][:measureBands]))
	if want := measureBandOf(440); loud != want {
		t.Fatalf("loudest band %d, want %d", loud, want)
	}
	if vecs[1][measureBands+loud] > 10 || vecs[1][49] > 10 || vecs[1][50] != 0 {
		t.Fatalf("steady tone: deviation %d flux %d silence %d", vecs[1][measureBands+loud], vecs[1][49], vecs[1][50])
	}
	// The scales are absolute: half scale is -6 dB for the band, -9 dB for the level (a full-scale sine is -3 dB there).
	near := func(got byte, want int) bool { return int(got) >= want-3 && int(got) <= want+3 }
	if !near(vecs[1][loud], 240) || !near(vecs[1][48], 232) {
		t.Fatalf("half-scale sine: band %d, level %d", vecs[1][loud], vecs[1][48])
	}
}

func TestMeasurerSilence(t *testing.T) {
	var last []byte
	m := newMeasurer(0, func(_ int, v []byte) { last = v })
	m.push(make([]float64, 2*tapRate+fpWindow))
	if last == nil || last[48] != 0 || last[50] != 255 {
		t.Fatalf("silence: %v", last)
	}
	// Bands, their deviations and the flux are at the bottom of their scales.
	if slices.Max(last[:2*measureBands]) != 0 || last[49] != 0 {
		t.Fatalf("silence: %v", last)
	}
}

// A run that starts at 125.4 s: second 125 is incomplete and skipped, the first vector is second 126.
func TestMeasurerStartsMidSecond(t *testing.T) {
	var secs []int
	m := newMeasurer(125.4, func(s int, _ []byte) { secs = append(secs, s) })
	m.push(sine(440, 0.5, 3*tapRate))
	if len(secs) == 0 || secs[0] != 126 {
		t.Fatalf("seconds %v", secs)
	}
}

// The same samples pushed in pieces of any size give the same vectors.
func TestMeasurerIsChunkIndependent(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	s := make([]float64, 5*tapRate+fpWindow)
	for i := range s {
		s[i] = float64(r.Intn(65536) - 32768)
	}
	run := func(next func() int) (secs []int, all []byte) {
		m := newMeasurer(7.3, func(sec int, v []byte) { secs = append(secs, sec); all = append(all, v...) })
		for rest := s; len(rest) > 0; {
			n := min(next(), len(rest))
			m.push(rest[:n])
			rest = rest[n:]
		}
		return secs, all
	}
	wantSecs, want := run(func() int { return len(s) })
	if len(wantSecs) == 0 {
		t.Fatal("no vector")
	}
	gotSecs, got := run(func() int { return 1 + r.Intn(3000) })
	if !slices.Equal(gotSecs, wantSecs) || !bytes.Equal(got, want) {
		t.Fatalf("pieces give seconds %v, whole gives %v; same vectors: %v", gotSecs, wantSecs, bytes.Equal(got, want))
	}
}
