package play

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"kinoria/internal/source"
	"kinoria/internal/xtream"
)

// movie: stream of a movie at the fake provider (stream_id 42).
var movie = source.Ref{Kind: "movie", ID: "42", Container: "mp4"}

// fakeProvider mimics an Xtream provider: the account address redirects to a streaming server
// (like most panels), which handles Range or refuses the stream when connections are saturated.
// opened counts the hits on the account address, served those on the streaming server.
type fakeProvider struct {
	srv            *httptest.Server
	opened, served atomic.Int32
}

func newFakeProvider(t *testing.T, busy bool) *fakeProvider {
	t.Helper()
	f := &fakeProvider{}
	data := []byte("0123456789ABCDEFGHIJ")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /movie/u/p/42.mp4", func(w http.ResponseWriter, r *http.Request) {
		f.opened.Add(1)
		http.Redirect(w, r, "/diffusion/42.mp4?jeton=abc", http.StatusFound)
	})
	mux.HandleFunc("GET /diffusion/42.mp4", func(w http.ResponseWriter, r *http.Request) {
		f.served.Add(1)
		if busy {
			http.Error(w, "max connections", http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		if r.Header.Get("Range") == "bytes=10-" {
			w.Header().Set("Content-Range", "bytes 10-19/20")
			w.WriteHeader(http.StatusPartialContent)
			w.Write(data[10:])
			return
		}
		w.Write(data)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeProvider) source() source.Source {
	return xtream.New(xtream.Config{URL: f.srv.URL, Username: "u", Password: "p"})
}

func TestDirectWithRange(t *testing.T) {
	src := newFakeProvider(t, false).source()
	req := httptest.NewRequest("GET", "/api/titles/1/stream", nil)
	req.Header.Set("Range", "bytes=10-")
	rec := httptest.NewRecorder()
	if err := ServeDirect(rec, req, src, movie); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "ABCDEFGHIJ" || rec.Header().Get("Content-Range") != "bytes 10-19/20" {
		t.Fatalf("response = %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
}

func TestBusyAndRemuxDecision(t *testing.T) {
	if DirectContainer("mkv") || !DirectContainer("mp4") {
		t.Fatal("an MKV must be remuxed, an MP4 played as is")
	}
	src := newFakeProvider(t, true).source()
	err := ServeDirect(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil), src, movie)
	if !errors.Is(err, source.ErrBusy) {
		t.Fatalf("connections saturated: %v", err)
	}
}

func TestRemuxArgs(t *testing.T) {
	args := RemuxArgs("http://127.0.0.1:1/k", 754.5, 1, AudioAAC)
	joined := strings.Join(args, " ")
	i := slices.Index(args, "-ss")
	if i < 0 || args[i+1] != "754.500" || i > slices.Index(args, "-i") {
		t.Fatalf("-ss must come before -i: %s", joined)
	}
	if j := slices.Index(args, "-seekable"); j < 0 || args[j+1] != "1" || j > slices.Index(args, "-i") {
		t.Fatalf("-seekable 1 must come before -i: %s", joined)
	}
	// Copied video starts on a keyframe: the audio must start there too, or it runs ahead of the picture (#147).
	if j := slices.Index(args, "-noaccurate_seek"); j < 0 || j > i {
		t.Fatalf("-noaccurate_seek must come before -ss: %s", joined)
	}
	for _, want := range []string{"-map 0:a:1?", "-nostats", "-c:v copy", "-c:a aac", "frag_keyframe+empty_moov", "pipe:1"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing argument %q: %s", want, joined)
		}
	}
	if a := RemuxArgs("u", 0, 0, AudioAAC); slices.Contains(a, "-ss") || slices.Contains(a, "-noaccurate_seek") {
		t.Fatal("no -ss at the start of the movie")
	}
}

func TestRemuxArgsHasNoToken(t *testing.T) {
	if strings.Contains(strings.Join(RemuxArgs("http://127.0.0.1:1/k", 0, 0, AudioAAC), " "), "Authorization") {
		t.Fatal("no authentication header must be passed to ffmpeg")
	}
}

func TestTranscodeArgs(t *testing.T) {
	args := TranscodeArgs("http://127.0.0.1:1/k", "/dev/dri/renderD128", 60, TranscodeOpts{Width: 3840, Height: 1632, HDR: true, Tonemap: true})
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"-hwaccel vaapi -hwaccel_device /dev/dri/renderD128 -hwaccel_output_format vaapi",
		"-vf tonemap_vaapi=format=nv12:t=bt709:m=bt709:p=bt709,scale_vaapi=w=1920:h=816:format=nv12",
		"-c:v h264_vaapi", "h264_metadata=colour_primaries=1", "-c:a aac", "frag_keyframe+empty_moov",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing argument %q: %s", want, joined)
		}
	}
	if slices.Index(args, "-ss") > slices.Index(args, "-i") || slices.Index(args, "-hwaccel") > slices.Index(args, "-i") {
		t.Fatalf("-ss and -hwaccel must come before -i: %s", joined)
	}
	// HDR without tone mapping (retry): neither output colour options nor BT.709 metadata (picture unchanged).
	raw := strings.Join(TranscodeArgs("u", "d", 0, TranscodeOpts{Width: 3840, Height: 2160, HDR: true}), " ")
	if strings.Contains(raw, "-colorspace") || strings.Contains(raw, "-color_trc") || strings.Contains(raw, "h264_metadata") {
		t.Fatalf("HDR without tone mapping: %s", raw)
	}
	sdr := strings.Join(TranscodeArgs("u", "d", 0, TranscodeOpts{Width: 1920, Height: 1080}), " ")
	if strings.Contains(sdr, "tonemap") || !strings.Contains(sdr, "-vf scale_vaapi=format=nv12 ") || strings.Contains(sdr, "-ss") {
		t.Fatalf("1080p SDR : %s", sdr)
	}
}

func TestTranscodeTarget(t *testing.T) {
	for _, c := range []struct{ w, h, ww, wh int }{
		{3840, 2160, 1920, 1080}, {3840, 1600, 1920, 800}, {1440, 1080, 1440, 1080}, {1280, 720, 1280, 720}, {0, 0, 0, 0}, {1998, 1080, 1920, 1036},
	} {
		if w, h := (TranscodeOpts{Width: c.w, Height: c.h}).target(); w != c.ww || h != c.wh {
			t.Errorf("%dx%d → %dx%d, expected %dx%d", c.w, c.h, w, h, c.ww, c.wh)
		}
	}
}

func TestLiveArgs(t *testing.T) {
	args := strings.Join(LiveArgs(false), " ")
	for _, want := range []string{"-f mpegts -i pipe:0", "-c:v copy", "-c:a aac", "frag_keyframe"} {
		if !strings.Contains(args, want) {
			t.Errorf("%q missing from %s", want, args)
		}
	}
	if strings.Contains(args, "-ss") {
		t.Errorf("no seeking in live: %s", args)
	}
}

// Audio for Safari and iOS: AC3/E-AC3 copied, multichannel converted to E-AC3 5.1, otherwise stereo AAC.
func TestAudioOut(t *testing.T) {
	for out, want := range map[AudioOut]string{
		AudioAAC:      "-c:a aac -ac 2",
		AudioCopy:     "-c:a copy",
		AudioSurround: "-c:a eac3 -ac 6",
	} {
		if got := strings.Join(RemuxArgs("u", 0, 0, out), " "); !strings.Contains(got, want) {
			t.Errorf("%d: %s", out, got)
		}
	}
}

// AAC 5.1: multichannel audio for browsers that only play AAC.
func TestAudioAAC51(t *testing.T) {
	if got := strings.Join(AudioAAC51.args(), " "); got != "-c:a aac -ac 6 -b:a 448k" || AudioAAC51.String() != "aac51" {
		t.Fatalf("AAC 5.1: %q %s", got, AudioAAC51)
	}
}

// Reason for an ffmpeg failure: the last error lines, without format lists (real NAS log).
func TestFFmpegReason(t *testing.T) {
	stderr := "yuv420p yuyv422 rgb24 bgr24 yuv422p\n    dst: vaapi\n" +
		"[vf#0:0 @ 0x7f3103426580] Error reinitializing filters!\n" +
		"[vf#0:0 @ 0x7f3103426580] Task finished with error code: -38 (Function not implemented)\n" +
		"[vost#0:0/h264_vaapi @ 0x7f31040fba80] [enc:h264_vaapi @ 0x7f3109122ec0] Could not open encoder before EOF\n" +
		"[vost#0:0/h264_vaapi @ 0x7f31040fba80] Task finished with error code: -22 (Invalid argument)\n" +
		"Conversion failed!\n"
	got := ffmpegReason(stderr)
	if !strings.Contains(got, "Error reinitializing filters!") || !strings.Contains(got, "Function not implemented") || strings.Contains(got, "yuv420p") || strings.Contains(got, "0x7f") {
		t.Fatalf("reason: %q", got)
	}
}

// ffmpeg lines about the GPU kept wherever they are: the reason for a fallback to software decoding.
func TestStderrCaptureKeepsGPULines(t *testing.T) {
	c := &stderrCapture{}
	c.Write([]byte("Input #0, matroska\n[hevc @ 0x1] Failed setup for format vaapi: hwaccel initialisation returned error.\n[AVHWDeviceContext @ 0x2] libva: va_openDriver() returns 0\nStream mapping:\n"))
	if len(c.gpu) != 2 || !strings.Contains(c.gpu[0], "hwaccel initialisation") {
		t.Fatalf("GPU lines: %q", c.gpu)
	}
}

// Provider refusal recognised only in a real ffmpeg HTTP message, not in a memory address.
func TestBusyReply(t *testing.T) {
	if !busyReply.MatchString("[http @ 0x55] HTTP error 503 Service Unavailable") || !busyReply.MatchString("Server returned 429 Too Many Requests") {
		t.Fatal("HTTP refusal not recognised")
	}
	if busyReply.MatchString("[vf#0:0 @ 0x7f3103426580] Error reinitializing filters! frame=  503 size=429kB") {
		t.Fatal("false refusal on an address or a counter")
	}
}

// Generous bitrate in 1080p, two-second buffer, a keyframe every two seconds based on the frame rate.
func TestTranscodeRates(t *testing.T) {
	a := strings.Join(TranscodeArgs("u", "d", 0, TranscodeOpts{Width: 3840, Height: 2160, FPS: 23.976}), " ")
	if !strings.Contains(a, "-b:v 12M -maxrate 18M -bufsize 36M -g 48") {
		t.Fatalf("1080p : %s", a)
	}
	b := strings.Join(TranscodeArgs("u", "d", 0, TranscodeOpts{Width: 1280, Height: 720, FPS: 50}), " ")
	if !strings.Contains(b, "-b:v 6M -maxrate 9M -bufsize 18M -g 100") {
		t.Fatalf("720p 50 fps: %s", b)
	}
}

// Old codecs are decoded by ffmpeg, then uploaded to the GPU for scaling and encoding (ticket #157).
func TestTranscodeArgsSoftwareDecode(t *testing.T) {
	joined := strings.Join(TranscodeArgs("http://127.0.0.1:1/k", "/dev/dri/renderD128", 0, TranscodeOpts{Width: 720, Height: 576, SoftwareDecode: true}), " ")
	for _, want := range []string{"-init_hw_device vaapi=va:/dev/dri/renderD128 -filter_hw_device va", "-vf format=nv12,hwupload,scale_vaapi=format=nv12", "-c:v h264_vaapi"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %s", want, joined)
		}
	}
	if strings.Contains(joined, "-hwaccel ") {
		t.Errorf("GPU decoding asked for an old codec: %s", joined)
	}
}
