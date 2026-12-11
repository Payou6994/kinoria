package play

import (
	"fmt"
	"testing"
)

func TestParseProbe(t *testing.T) {
	out := "chapter|start_time=0.000000|end_time=247.080000|tag:title=00:00:00.000\n" +
		"chapter|start_time=247.080000|end_time=3432.262000|tag:title=Intro\n" +
		"format|duration=3486.528000|size=2023560739\n"
	got := ParseProbe(out)
	if len(got) != 2 || got[1].Start != 247.08 || got[1].End != 3432.262 || got[1].Title != "Intro" {
		t.Fatalf("got %+v", got)
	}
	if len(ParseProbe("format|duration=1\n")) != 0 {
		t.Fatal("no chapters expected")
	}
}

// Measured frames: Lanterns S1E5 (a dark night scene, then pages of credits), Scott Pilgrim S1E3 (pages full of
// names).
func TestCreditsSpans(t *testing.T) {
	frame := func(at, min, avg, high, sat float64) string {
		return fmt.Sprintf("[Parsed_metadata_2 @ 0x1] frame:1 pts:1 pts_time:%g\n"+
			"[Parsed_metadata_2 @ 0x1] lavfi.signalstats.YMIN=%g\n[Parsed_metadata_2 @ 0x1] lavfi.signalstats.YLOW=21\n"+
			"[Parsed_metadata_2 @ 0x1] lavfi.signalstats.YAVG=%g\n[Parsed_metadata_2 @ 0x1] lavfi.signalstats.YHIGH=%g\n"+
			"[Parsed_metadata_2 @ 0x1] lavfi.signalstats.SATAVG=%g\n", at, min, avg, high, sat)
	}
	night := frame(0, 16, 27.2, 35, 1.9) + frame(2, 16, 27.5, 35, 1.9) + frame(16, 16, 27.3, 35, 1.9)
	pages := frame(18, 15, 15.5, 16, 0.2) + frame(20, 15, 17.7, 16, 0.2) + frame(22, 15, 27, 46, 1.4) + frame(40, 15, 17, 16, 0.1)
	got := creditsSpans(night+pages+frame(100, 15, 17, 16, 0.1), 3049)
	if len(got) != 2 || got[0].Start != 3067 || got[0].End != 3089 || got[1].Start != 3149 {
		t.Fatalf("got %+v", got)
	}
	// A scene before the credits, dark but coloured.
	if _, likely := creditsPage(16, 26.8, 43, 4.2); likely {
		t.Fatal("a dark coloured scene is not a page of credits")
	}
	if _, likely := creditsPage(16, 27, 46, 1.4); !likely {
		t.Fatal("a page full of names is likely a page of credits")
	}
	// Lanterns S1E6: a dark grey scene (likely pages) just before the credits: they start on the first sure page.
	grey := frame(3069, 17, 25.8, 31, 1.4) + frame(3077, 19, 30.1, 46, 1.3) + frame(3085, 19, 26.3, 35, 0.6)
	got = creditsSpans(grey+frame(3087, 0, 17.6, 16, 0.2)+frame(3093, 0, 16.6, 16, 0.2), 0)
	if len(got) != 1 || got[0].Start != 3087 || got[0].End != 3093 {
		t.Fatalf("dark grey scene then credits: %+v", got)
	}
	// Lanterns S1E4: a dark grey scene alone is no stretch of credits.
	if got := creditsSpans(frame(2806, 15, 23.5, 35, 1.1)+frame(2821, 15, 21.8, 28, 0.7)+frame(2836, 15, 22.1, 29, 0.8), 0); len(got) != 0 {
		t.Fatalf("dark grey scene alone: %+v", got)
	}
}

func TestProbeDuration(t *testing.T) {
	if d := ProbeDuration("chapter|start_time=0\nformat|duration=2892.960000|size=1\n"); d != 2892.96 {
		t.Fatalf("got %v", d)
	}
	if d := ProbeDuration(""); d != 0 {
		t.Fatalf("got %v", d)
	}
}

// The best phase wins, and its delay corrects where the match starts in b.
func TestCommonPhases(t *testing.T) {
	a := make([]uint32, 600)
	x := uint32(2463534242)
	for i := range a {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		a[i] = x
	}
	var b Fingerprints
	for k := range b {
		b[k] = make([]uint32, 600)
		copy(b[k], a)
		if k != 2 {
			for i := range b[k] {
				b[k][i] ^= 0xFFFF // another phase: half the bits differ
			}
		}
	}
	m, ok := CommonPhases(a, b, 10)
	if !ok || m.Length < 30 || m.StartB != m.StartA+2*FingerprintHop/Phases {
		t.Fatalf("got %+v %v", m, ok)
	}
}
