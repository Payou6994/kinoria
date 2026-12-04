package play

import (
	"math"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Lines of ffmpeg 8's -debug_ts for a seek to 17 s in a file with a keyframe at 10 s: the conversion begins at 9.92 s
// (the audio's first packet), not at 17 s (ticket #157).
func TestMuxStart(t *testing.T) {
	var got []float64
	m := muxStart{report: func(dts float64) { got = append(got, dts) }}
	lines := []string{
		"[vist#0:0/h264 @ 0x1] demuxer -> ist_index:0:0 type:video pkt_pts:10000 pkt_pts_time:10 pkt_dts:NOPTS",
		"[vost#0:0/copy @ 0x2] muxer <- pts:-112000 pts_time:-7 dts:-113280 dts_time:-7.08 duration:640 duration_time:0.04 size:10990",
		"[aost#0:1/aac @ 0x3] muxer <- pts:-312156 pts_time:-7.07837 dts:-312156 dts_time:-7.07837 duration:1024",
	}
	for i := 0; i < muxLines; i++ {
		lines = append(lines, "[vost#0:0/copy @ 0x2] muxer <- pts:-110720 pts_time:-6.92 dts:-112640 dts_time:-7.04 duration:640")
	}
	text := strings.Join(lines, "\n") + "\n"
	// Written in pieces cut in the middle of lines, as ffmpeg's pipe delivers them.
	for i := 0; i < len(text); i += 37 {
		m.write([]byte(text[i:min(i+37, len(text))]))
	}
	m.flush()
	if len(got) != 1 || math.Abs(got[0]-(-7.08)) > 1e-9 {
		t.Fatalf("reported %v, want one -7.08", got)
	}
	if start := 17 + got[0]; math.Abs(start-9.92) > 1e-9 {
		t.Fatalf("real start %v", start)
	}
	if !ValidSeekToken("0123456789abcdef") || ValidSeekToken("../x") {
		t.Fatal("token check")
	}
}

// End to end with the real ffmpeg (skipped without it): a remux started at 17 s on a file whose keyframes are every
// 10 s reports a real start near 10 s.
func TestRemuxRealStart(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg absent")
	}
	in := filepath.Join(t.TempDir(), "in.mkv")
	gen := exec.Command("ffmpeg", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=440", "-t", "25", "-c:v", "libx264", "-g", "250", "-keyint_min", "250",
		"-sc_threshold", "0", "-c:a", "ac3", in)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Skipf("test file not made: %v %s", err, out)
	}
	// Served over HTTP like the local relay (RemuxArgs carries HTTP options).
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, in) }))
	defer files.Close()
	var real float64
	got := false
	r := httptest.NewRequest("GET", "/stream", nil)
	w := httptest.NewRecorder()
	if _, err := runFFmpegInput(w, r, "remux", 17, RemuxArgs(files.URL+"/in.mkv", 17, 0, AudioOut(0)), nil, nil, func(dts float64) {
		real, got = 17+dts, true
	}); err != nil {
		t.Fatal(err)
	}
	if !got || real < 9.5 || real > 10.5 {
		t.Fatalf("real start %v (reported %v), want about 10", real, got)
	}
	if w.Body.Len() == 0 {
		t.Fatal("no stream")
	}
}
