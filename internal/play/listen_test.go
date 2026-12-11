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

// Lanterns S1E5 measured: a dark scene (90 % of the picture under 35), then credits pages (under 16), one busier.
func TestCreditsSpans(t *testing.T) {
	frame := func(at, min, high float64) string {
		return fmt.Sprintf("[Parsed_metadata_3 @ 0x1] frame:1 pts:1 pts_time:%g\n"+
			"[Parsed_metadata_3 @ 0x1] lavfi.signalstats.YMIN=%g\n[Parsed_metadata_3 @ 0x1] lavfi.signalstats.YLOW=21\n"+
			"[Parsed_metadata_3 @ 0x1] lavfi.signalstats.YHIGH=%g\n", at, min, high)
	}
	log := frame(0, 16, 35) + frame(2, 16, 35) + frame(18, 15, 16) + frame(20, 15, 16) + frame(22, 15, 97) +
		frame(40, 15, 16) + frame(100, 15, 16)
	got := creditsSpans(log, 3049)
	if len(got) != 2 || got[0].Start != 3067 || got[0].End != 3089 || got[1].Start != 3149 {
		t.Fatalf("got %+v", got)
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
