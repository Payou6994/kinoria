package play

import "testing"

const ffmpegHead = `Input #0, matroska,webm, from 'http://127.0.0.1:1/k':
  Metadata:
    title           : Film
  Duration: 01:52:10.03, start: 0.000000, bitrate: 5651 kb/s
  Stream #0:0: Video: hevc (Main 10), yuv420p10le(tv, bt2020nc/bt2020/smpte2084), 3840x1632, SAR 1:1 DAR 40:17, 23.98 fps (default)
  Stream #0:1(fre): Audio: ac3, 48000 Hz, 5.1(side), fltp, 640 kb/s (default)
      Metadata:
        title           : VFF
  Stream #0:2(eng): Audio: eac3, 48000 Hz, stereo, fltp, 224 kb/s
  Stream #0:5(eng): Audio: dts (DTS-HD MA), 48000 Hz, 7.1, s32p (24 bit)
  Stream #0:3(fre): Subtitle: subrip (default) (forced)
      Metadata:
        title           : Forcés
  Stream #0:4(und): Subtitle: hdmv_pgs_subtitle
Stream mapping:
  Stream #0:0 -> #0:0 (copy)
Output #0, mp4, to 'pipe:1':
  Stream #0:0: Video: hevc
`

func TestParseTracks(t *testing.T) {
	got := parseTracks(ffmpegHead)
	want := []Track{
		{Kind: "audio", Index: 0, Lang: "fre", Codec: "ac3", Channels: "5.1(side)", Title: "VFF", Default: true},
		{Kind: "audio", Index: 1, Lang: "eng", Codec: "eac3", Channels: "stereo"},
		{Kind: "audio", Index: 2, Lang: "eng", Codec: "dts", Channels: "7.1", Profile: "DTS-HD MA"},
		{Kind: "subtitle", Index: 0, Lang: "fre", Codec: "subrip", Title: "Forcés", Default: true, Forced: true},
		{Kind: "subtitle", Index: 1, Codec: "hdmv_pgs_subtitle"},
	}
	if len(got) != len(want) {
		t.Fatalf("%d tracks, expected %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("track %d = %+v, expected %+v", i, got[i], want[i])
		}
	}
}

func TestStderrCaptureCallsOnHeadOnce(t *testing.T) {
	calls := 0
	c := &stderrCapture{onHead: func(s string) { calls++ }}
	c.Write([]byte(ffmpegHead[:200]))
	c.Write([]byte(ffmpegHead[200:]))
	c.Write([]byte("[aac] erreur finale\n"))
	if calls != 1 || c.String() != "[aac] erreur finale\n" {
		t.Fatalf("calls %d, end %q", calls, c.String())
	}
}

func TestParseDuration(t *testing.T) {
	if d := parseDuration(ffmpegHead); d != 1*3600+52*60+10 {
		t.Fatalf("duration = %d", d)
	}
	if parseDuration("Input #0, mpegts\n  Duration: N/A, start: 0") != 0 {
		t.Fatal("duration unknown")
	}
}
