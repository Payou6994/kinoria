package play

import "testing"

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

func TestBlackLine(t *testing.T) {
	m := blackLine.FindAllStringSubmatch("[blackdetect @ 0x1] black_start:12.5 black_end:40 black_duration:27.5\n", -1)
	if len(m) != 1 || m[0][1] != "12.5" || m[0][2] != "40" {
		t.Fatalf("got %v", m)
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
