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
	if creditsPage(16, 26.8, 43, 4.2) {
		t.Fatal("a dark coloured scene is not a page of credits")
	}
	if !creditsPage(16, 27, 46, 1.4) {
		t.Fatal("a page full of names is a page of credits")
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
