package play

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"kinoria/internal/dispatcharr"
	"kinoria/internal/source"
)

const movie = "0123456789abcdef0123456789abcdef"

// fakeDispatcharr imite la connexion, les sources d'un film et le proxy VOD (redirection vers une session, Range).
func fakeDispatcharr(t *testing.T, busy bool, ext string) *httptest.Server {
	t.Helper()
	data := []byte("0123456789ABCDEFGHIJ")
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/accounts/token/", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"access":"jeton","refresh":"r"}`)
	})
	mux.HandleFunc("GET /api/vod/movies/42/providers/", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `[{"stream_id": 9001, "container_extension": "`+ext+`"}]`)
	})
	mux.HandleFunc("GET /proxy/vod/movie/"+movie, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer jeton" {
			http.Error(w, "auth", http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, "/proxy/vod/movie/"+movie+"/vod_1_abc", http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /proxy/vod/movie/"+movie+"/vod_1_abc", func(w http.ResponseWriter, r *http.Request) {
		if busy {
			http.Error(w, "Connection limit exceeded for profile", http.StatusTooManyRequests)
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
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestDirectWithRange(t *testing.T) {
	srv := fakeDispatcharr(t, false, "MP4")
	dc := dispatcharr.New(srv.URL, "u", "p")
	info, err := New().Probe(context.Background(), dc, movie, 42)
	if err != nil || info.Mode != Direct || info.Container != "mp4" {
		t.Fatalf("Probe = %+v, %v", info, err)
	}
	req := httptest.NewRequest("GET", "/api/titles/1/stream", nil)
	req.Header.Set("Range", "bytes=10-")
	rec := httptest.NewRecorder()
	if err := ServeDirect(rec, req, dc, source.Ref{Kind: "movie", ID: movie}); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "ABCDEFGHIJ" || rec.Header().Get("Content-Range") != "bytes 10-19/20" {
		t.Fatalf("réponse = %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
}

func TestBusyAndRemuxDecision(t *testing.T) {
	srv := fakeDispatcharr(t, true, "mkv")
	dc := dispatcharr.New(srv.URL, "u", "p")
	info, err := New().Probe(context.Background(), dc, movie, 42)
	if err != nil || info.Mode != Remux {
		t.Fatalf("un MKV doit être remuxé : %+v, %v", info, err)
	}
	err = ServeDirect(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil), dc, source.Ref{Kind: "movie", ID: movie})
	if !errors.Is(err, dispatcharr.ErrBusy) {
		t.Fatalf("connexions saturées : %v", err)
	}
}

func TestRemuxArgs(t *testing.T) {
	args := RemuxArgs("http://127.0.0.1:1/k", 754.5, 1)
	joined := strings.Join(args, " ")
	i := slices.Index(args, "-ss")
	if i < 0 || args[i+1] != "754.500" || i > slices.Index(args, "-i") {
		t.Fatalf("-ss doit précéder -i : %s", joined)
	}
	if j := slices.Index(args, "-seekable"); j < 0 || args[j+1] != "1" || j > slices.Index(args, "-i") {
		t.Fatalf("-seekable 1 doit précéder -i : %s", joined)
	}
	for _, want := range []string{"-map 0:a:1?", "-nostats", "-c:v copy", "-c:a aac", "frag_keyframe+empty_moov", "pipe:1"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("argument manquant %q : %s", want, joined)
		}
	}
	if a := RemuxArgs("u", 0, 0); slices.Contains(a, "-ss") {
		t.Fatal("pas de -ss au début du film")
	}
}

func TestRemuxArgsHasNoToken(t *testing.T) {
	if strings.Contains(strings.Join(RemuxArgs("http://127.0.0.1:1/k", 0, 0), " "), "Authorization") {
		t.Fatal("le jeton Dispatcharr ne doit plus être passé à ffmpeg")
	}
}

func TestTranscodeArgs(t *testing.T) {
	args := TranscodeArgs("http://127.0.0.1:1/k", "/dev/dri/renderD128", 60, TranscodeOpts{Width: 3840, Height: 1632, HDR: true, Tonemap: true})
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"-hwaccel vaapi -hwaccel_device /dev/dri/renderD128 -hwaccel_output_format vaapi",
		"-vf tonemap_vaapi=format=nv12:t=bt709:m=bt709:p=bt709,scale_vaapi=w=1920:h=816:format=nv12",
		"-c:v h264_vaapi", "-color_trc bt709", "-c:a aac", "frag_keyframe+empty_moov",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("argument manquant %q : %s", want, joined)
		}
	}
	if slices.Index(args, "-ss") > slices.Index(args, "-i") || slices.Index(args, "-hwaccel") > slices.Index(args, "-i") {
		t.Fatalf("-ss et -hwaccel doivent précéder -i : %s", joined)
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
			t.Errorf("%dx%d → %dx%d, attendu %dx%d", c.w, c.h, w, h, c.ww, c.wh)
		}
	}
}
