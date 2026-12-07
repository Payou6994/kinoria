package play

import (
	"bytes"
	"math"
	"os"
	"os/exec"
	"path/filepath"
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
