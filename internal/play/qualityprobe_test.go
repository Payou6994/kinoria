package play

import (
	"os"
	"testing"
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
