package play

import (
	"strings"
	"testing"
)

// Browser live (ticket #157): interlaced, MPEG-2 and (for browsers without it) HEVC channels go through the GPU.
func TestLiveTranscode(t *testing.T) {
	gpu := LiveOpts{GPU: true, Device: "/dev/dri/renderD128"}
	cases := []struct {
		f    FileInfo
		o    LiveOpts
		want bool
	}{
		{FileInfo{VideoCodec: "h264"}, gpu, false},
		{FileInfo{VideoCodec: "h264", Interlaced: true}, gpu, true},
		{FileInfo{VideoCodec: "mpeg2video"}, gpu, true},
		{FileInfo{VideoCodec: "hevc"}, gpu, false},
		{FileInfo{VideoCodec: "hevc"}, LiveOpts{GPU: true, NoHEVC: true}, true},
		{FileInfo{VideoCodec: "h264", Interlaced: true}, LiveOpts{}, false}, // no GPU: copied as before
	}
	for _, c := range cases {
		if got := liveTranscode(c.f, c.o); got != c.want {
			t.Errorf("%+v %+v: %v, want %v", c.f, c.o, got, c.want)
		}
	}
}

func TestLiveTranscodeArgs(t *testing.T) {
	joined := strings.Join(LiveTranscodeArgs(false, "/dev/dri/renderD128", FileInfo{VideoCodec: "h264", Width: 1920, Height: 1080, Interlaced: true}), " ")
	for _, want := range []string{"-hwaccel vaapi -hwaccel_device /dev/dri/renderD128 -hwaccel_output_format vaapi",
		"-f mpegts -i pipe:0", "-vf deinterlace_vaapi=rate=field,scale_vaapi=format=nv12", "-c:v h264_vaapi", "-c:a aac"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %s", want, joined)
		}
	}
	joined = strings.Join(LiveTranscodeArgs(true, "/dev/dri/renderD128", FileInfo{VideoCodec: "mpeg2video", Width: 720, Height: 576, Interlaced: true}), " ")
	for _, want := range []string{"-init_hw_device vaapi=va:/dev/dri/renderD128 -filter_hw_device va",
		"-vf format=nv12,hwupload,deinterlace_vaapi=rate=field,scale_vaapi=format=nv12", "-probesize 16000000"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %s", want, joined)
		}
	}
}

func TestParseFileInterlaced(t *testing.T) {
	head := "Input #0, mpegts, from 'pipe:0':\n  Stream #0:0[0x100]: Video: h264 (High) ([27][0][0][0] / 0x001B), yuv420p(tv, bt709, top first), 1920x1080 [SAR 1:1 DAR 16:9], 25 fps\n"
	if f := parseFile(head); !f.Interlaced || f.VideoCodec != "h264" || f.Height != 1080 {
		t.Fatalf("interlaced channel: %+v", f)
	}
	if f := parseFile(strings.Replace(head, ", top first", "", 1)); f.Interlaced {
		t.Fatal("progressive channel read as interlaced")
	}
}
