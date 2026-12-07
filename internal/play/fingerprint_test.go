package play

import (
	"math"
	"math/rand"
	"testing"
)

// music: a deterministic « theme » (two notes with their harmonics, changing every 250 ms), the same in both episodes.
func music(seconds float64, seed int64) []int16 {
	r := rand.New(rand.NewSource(seed))
	n := int(seconds * tapRate)
	out := make([]int16, n)
	notes := []float64{330, 392, 440, 494, 523, 587, 659, 698, 784, 880, 988, 1047}
	var f1, f2 float64
	for i := 0; i < n; i++ {
		if i%(tapRate/4) == 0 {
			f1, f2 = notes[r.Intn(len(notes))], notes[r.Intn(len(notes))]
		}
		t := float64(i) / tapRate
		v := 0.0
		for h := 1.0; h <= 6; h++ { // harmonics: a broad spectrum, like real instruments
			v += (3000*math.Sin(2*math.Pi*f1*h*t) + 2000*math.Sin(2*math.Pi*f2*h*t)) / h
		}
		out[i] = int16(v)
	}
	return out
}

// speech: what differs between episodes (another theme, quieter, plus noise).
func speech(seconds float64, seed int64) []int16 {
	r := rand.New(rand.NewSource(seed))
	m := music(seconds, seed+1000)
	for i := range m {
		m[i] = int16(float64(m[i])*0.5 + r.NormFloat64()*1500)
	}
	return m
}

func episode(parts ...[]int16) []uint32 {
	f := newFingerprinter()
	for _, p := range parts {
		v := make([]float64, len(p))
		for i, x := range p {
			v[i] = float64(x)
		}
		f.push(v)
	}
	return f.result().Head
}

// The same 45 s opening, after a 70 s cold open in one episode and 20 s in the other, at another volume and with
// noise in the second: found within a second.
func TestCommonOpening(t *testing.T) {
	theme := music(45, 7)
	quiet := make([]int16, len(theme))
	r := rand.New(rand.NewSource(3))
	for i, v := range theme {
		quiet[i] = int16(float64(v)*0.6 + r.NormFloat64()*300)
	}
	a := episode(speech(70, 1), theme, speech(200, 2))
	b := episode(speech(20, 3), quiet, speech(200, 4))
	m, ok := Common(a, b, 15)
	if !ok {
		t.Fatal("opening not found")
	}
	if math.Abs(m.StartA-70) > 1 || math.Abs(m.StartB-20) > 1 || math.Abs(m.Length-45) > 2.5 {
		t.Fatalf("opening at %.1f s / %.1f s for %.1f s, want 70 / 20 for 45", m.StartA, m.StartB, m.Length)
	}
}

// Two episodes without shared music: nothing found.
func TestCommonNothing(t *testing.T) {
	if m, ok := Common(episode(speech(240, 11)), episode(speech(240, 12)), 15); ok {
		t.Fatalf("found %+v in unrelated audio", m)
	}
}

func TestParseChapters(t *testing.T) {
	head := `Input #0, matroska,webm, from 'pipe:0':
  Duration: N/A, start: 0.000000, bitrate: N/A
  Chapters:
    Chapter #0:0: start 0.000000, end 95.512000
      Metadata:
        title           : Intro
    Chapter #0:1: start 95.512000, end 2501.000000
      Metadata:
        title           : Chapter 2
  Stream #0:0: Video: hevc (Main 10), yuv420p10le(tv), 3840x2160
`
	c := parseChapters(head)
	if len(c) != 2 || c[0].Title != "Intro" || c[0].End != 95.512 || c[1].Start != 95.512 || c[1].Title != "Chapter 2" {
		t.Fatalf("chapters: %+v", c)
	}
}
