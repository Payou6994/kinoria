package play

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kinoria/internal/source"
)

const sampleVTT = "WEBVTT\n\n00:00:01.000 --> 00:00:03.500\nBonjour\n\n00:01:02.250 --> 00:01:04.000\n<i>Deux</i>\nlignes\n\n01:00:00.000 --> 01:00:01.000\nFin\n"

func TestReadVTT(t *testing.T) {
	cues, err := parseVTT([]byte(strings.ReplaceAll(sampleVTT, "\n", "\r\n")))
	if err != nil || len(cues) != 3 {
		t.Fatalf("cues: %+v %v", cues, err)
	}
	if cues[0].Start != 1 || cues[0].End != 3.5 || cues[0].Text != "Bonjour" {
		t.Fatalf("first cue: %+v", cues[0])
	}
	if cues[1].Start != 62.25 || cues[1].Text != "<i>Deux</i>\nlignes" || cues[2].Start != 3600 {
		t.Fatalf("following cues: %+v", cues[1:])
	}
}

func TestSubtitleSession(t *testing.T) {
	p := New()
	ref := source.Ref{Kind: "movie", ID: "42"}
	p.tracks.set(trackKey(ref), []Track{
		{Kind: "audio", Index: 0},
		{Kind: "subtitle", Index: 0, Codec: "subrip", Lang: "fre"},
		{Kind: "subtitle", Index: 1, Codec: "hdmv_pgs_subtitle", Lang: "eng"},
		{Kind: "subtitle", Index: 2, Codec: "ass", Lang: "eng"},
	}, 0)
	p.subs.root = t.TempDir()

	if args, _ := p.beginSubs(ref, "PAS-VALIDE", "1:1:0"); args != nil {
		t.Fatal("invalid id accepted")
	}
	args, end := p.beginSubs(ref, "abcdef123456", "1:1:0")
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-map 0:s:0 -c:s webvtt") || !strings.Contains(joined, "-map 0:s:2 ") || strings.Contains(joined, "0:s:1") {
		t.Fatalf("only text subtitles are extracted: %s", joined)
	}
	// Cue being written (file cut in the middle): held back while the conversion runs.
	vtt := filepath.Join(p.subs.root, "abcdef123456-0.vtt")
	if err := os.WriteFile(vtt, []byte(strings.TrimSuffix(sampleVTT, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	cues, ended, ok := p.Cues("abcdef123456", "1:1:0", 0, 0)
	if !ok || ended || len(cues) != 2 {
		t.Fatalf("in progress: %d cues, end %v, ok %v", len(cues), ended, ok)
	}
	// Complete cue: served at once, even during the conversion.
	if err := os.WriteFile(vtt, []byte(sampleVTT), 0o600); err != nil {
		t.Fatal(err)
	}
	if cues, _, _ := p.Cues("abcdef123456", "1:1:0", 0, 0); len(cues) != 3 {
		t.Fatalf("complete cue held back: %d", len(cues))
	}
	if _, _, ok := p.Cues("abcdef123456", "2:1:0", 0, 0); ok {
		t.Fatal("another account does not read the cues")
	}
	if _, _, ok := p.Cues("abcdef123456", "1:1:0", 1, 0); ok {
		t.Fatal("image track: no cues")
	}
	end()
	cues, ended, _ = p.Cues("abcdef123456", "1:1:0", 0, 2)
	if !ended || len(cues) != 1 || cues[0].Text != "Fin" {
		t.Fatalf("after the end: %+v %v", cues, ended)
	}
	if cues, _, ok := p.Cues("abcdef123456", "1:1:0", 2, 0); !ok || len(cues) != 0 {
		t.Fatalf("file not created yet: %+v %v", cues, ok)
	}
}
