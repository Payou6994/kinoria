package play

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"kinoria/internal/source"
)

func probeJSON(t *testing.T, name string) (FileInfo, int64) {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	f, size, err := parseProbeJSON(b)
	if err != nil {
		t.Fatal(err)
	}
	return f, size
}

func TestParseProbeJSONHDR10(t *testing.T) {
	f, size := probeJSON(t, "probe_hdr10.json")
	if f.HDR != "HDR10" || f.Width != 3840 || f.Height != 2160 || f.VideoCodec != "hevc" {
		t.Fatalf("video: %+v", f)
	}
	if size != 58123456789 {
		t.Fatalf("size = %d", size)
	}
	if f.Duration != 7266 {
		t.Fatalf("duration = %d", f.Duration)
	}
	if len(f.Tracks) != 2 {
		t.Fatalf("tracks: %+v", f.Tracks)
	}
	a := f.Tracks[0]
	if a.Kind != "audio" || a.Index != 0 || a.Codec != "truehd" || a.Channels != "7.1" || Channels(a.Channels) != 8 || a.Lang != "eng" || a.Title != "TrueHD Atmos" || !a.Default {
		t.Fatalf("audio: %+v", a)
	}
	s := f.Tracks[1]
	if s.Kind != "subtitle" || s.Index != 0 || s.Lang != "fre" || !s.Forced {
		t.Fatalf("subtitle: %+v", s)
	}
}

func TestParseProbeJSONDolbyVisionProfile5(t *testing.T) {
	f, _ := probeJSON(t, "probe_dv5.json")
	if f.HDR != "Dolby Vision" || f.DVProfile != 5 {
		t.Fatalf("got %+v", f)
	}
}

func TestParseProbeJSONNoSize(t *testing.T) {
	f, size := probeJSON(t, "probe_nosize.json")
	if size != 0 || f.HDR != "" || f.Width != 1920 || f.Height != 1080 || f.Duration != 5400 {
		t.Fatalf("got %+v size %d", f, size)
	}
	if len(f.Tracks) != 1 || f.Tracks[0].Lang != "" {
		t.Fatalf("tracks: %+v", f.Tracks)
	}
}

func TestParseProbeJSONHLGAndInvalid(t *testing.T) {
	f, _, err := parseProbeJSON([]byte(`{"streams":[{"codec_type":"video","codec_name":"hevc","width":1920,"height":1080,"color_transfer":"arib-std-b67"}]}`))
	if err != nil || f.HDR != "HLG" {
		t.Fatalf("got %+v %v", f, err)
	}
	if _, _, err := parseProbeJSON([]byte("not json")); err == nil {
		t.Fatal("invalid JSON must fail")
	}
}

// End to end with the real ffprobe (skipped without it): the header is read through the relay, and the size comes
// with it.
func TestProbeQualityThroughRelay(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe absent")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg absent")
	}
	in := filepath.Join(t.TempDir(), "in.mkv")
	gen := exec.Command("ffmpeg", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25",
		"-t", "2", "-c:v", "libx264", in)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Skipf("test file not made: %v %s", err, out)
	}
	data, err := os.ReadFile(in)
	if err != nil {
		t.Fatal(err)
	}
	f, size, err := New().ProbeQuality(context.Background(), &fakeDirect{data: string(data)}, movie)
	if err != nil {
		t.Fatal(err)
	}
	if f.VideoCodec != "h264" || f.Width != 320 || size != int64(len(data)) {
		t.Fatalf("got %+v, size %d (file %d)", f, size, len(data))
	}
}

// A probe that never asked the provider for the file says so (ErrNotOpened): its connection was not used.
func TestProbeQualityNotOpened(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe absent")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	src := &openCounter{Source: &fakeDirect{data: "0123456789"}}
	_, _, err := New().ProbeQuality(ctx, src, movie)
	if !errors.Is(err, ErrNotOpened) || src.n.Load() != 0 {
		t.Fatalf("err %v, opens %d", err, src.n.Load())
	}
}

// The file description of a conversion comes with the size the relay learnt, so the bitrate can be measured.
func TestRememberPassesSize(t *testing.T) {
	p := New()
	got := make(chan int64, 1)
	p.OnFile = func(_ source.Ref, _ FileInfo, size int64) { got <- size }
	head := "Input #0, matroska,webm, from 'x':\n  Duration: 01:30:00.00, start: 0.000000, bitrate: 5000 kb/s\n  Stream #0:0: Video: hevc (Main 10), yuv420p10le(tv), 3840x2160\n"
	p.remember(movie, func() int64 { return 4_500_000_000 })(head)
	select {
	case size := <-got:
		if size != 4_500_000_000 {
			t.Fatalf("size %d", size)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnFile not called")
	}
}
