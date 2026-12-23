package play

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kinoria/internal/source"
)

// silentOnce: a provider whose first answer stops after 3 bytes without closing; the next ones are complete.
type silentOnce struct {
	fakeDirect
	opens, open atomic.Int32
	most        atomic.Int32
}

func (s *silentOnce) Stream(source.Ref) source.Stream { return silentStream{s} }

type silentStream struct{ s *silentOnce }

func (st silentStream) Open(ctx context.Context, rng string) (*http.Response, error) {
	resp, err := fakeDirectStream{&st.s.fakeDirect}.Open(ctx, rng)
	if err != nil {
		return nil, err
	}
	now := st.s.open.Add(1)
	st.s.most.Store(max(st.s.most.Load(), now))
	b := &silentBody{r: resp.Body, closed: make(chan struct{}), n: &st.s.open}
	if st.s.opens.Add(1) == 1 {
		b.r, b.silent = io.LimitReader(resp.Body, 3), true
	}
	resp.Body = b
	return resp, nil
}

type silentBody struct {
	r      io.Reader
	silent bool
	closed chan struct{}
	done   atomic.Bool
	n      *atomic.Int32
}

func (b *silentBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err == io.EOF && b.silent {
		<-b.closed
		return 0, errors.New("closed")
	}
	return n, err
}

func (b *silentBody) Close() error {
	if b.done.CompareAndSwap(false, true) {
		close(b.closed)
		b.n.Add(-1)
	}
	return nil
}

func fastStall(t *testing.T) {
	saved := providerStall
	providerStall = 60 * time.Millisecond
	t.Cleanup(func() { providerStall = saved })
}

// A provider that goes silent without closing is a cut like another: the file is resumed, one connection at a time.
func TestSilentProviderResumed(t *testing.T) {
	fastResume(t)
	fastStall(t)
	const data = "0123456789abcdefghij"
	t.Run("original file", func(t *testing.T) {
		src := &silentOnce{fakeDirect: fakeDirect{data: data}}
		r := httptest.NewRequest("GET", "/x", nil)
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		w := httptest.NewRecorder()
		if err := ServeDirect(w, r.WithContext(ctx), src, movie); err != nil || w.Body.String() != data {
			t.Fatalf("got %q, %v", w.Body.String(), err)
		}
		if src.most.Load() != 1 || src.open.Load() != 0 {
			t.Fatalf("connections: %d at once, %d left", src.most.Load(), src.open.Load())
		}
	})
	t.Run("conversion", func(t *testing.T) {
		src := &silentOnce{fakeDirect: fakeDirect{data: data}}
		url, done, err := New().relay.register(src, movie)
		if err != nil {
			t.Fatal(err)
		}
		defer done()
		if _, body := relayGet(t, url, "bytes=2-"); body != data[2:] {
			t.Fatalf("got %q", body)
		}
	})
}

// A viewer who pauses is not a silent provider: nothing is reopened, however long the wait between two reads.
func TestPausedViewerIsNotAStall(t *testing.T) {
	fastStall(t)
	g := guardStall(io.NopCloser(strings.NewReader("abcdef")))
	p := make([]byte, 3)
	if n, err := g.Read(p); n != 3 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	time.Sleep(4 * providerStall)
	if n, err := g.Read(p); n != 3 || err != nil {
		t.Fatalf("after a pause: %d %v", n, err)
	}
}

// A conversion started at the beginning (whole file, 200) survives a cut like the one started further on (206).
func TestRelayResumesCutWholeFile(t *testing.T) {
	fastResume(t)
	src := &fakeDirect{data: "0123456789abcdefghij", cutWhole: 1}
	url, done, err := New().relay.register(src, movie)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if resp, body := relayGet(t, url, ""); resp.StatusCode != http.StatusOK || body != src.data {
		t.Fatalf("whole file cut = %d %q", resp.StatusCode, body)
	}
}

// brokenWriter fails from its second write on, its request still alive (HLS segmenting stopped: disk full).
type brokenWriter struct {
	httptest.ResponseRecorder
	n int
}

func (w *brokenWriter) Write(b []byte) (int, error) {
	if w.n++; w.n > 1 {
		return 0, errors.New("broken pipe")
	}
	return len(b), nil
}

// The conversion stops when nobody can take its output any more, instead of holding the provider's connection.
func TestConversionStopsWithItsOutput(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg absent")
	}
	args := []string{"-v", "error", "-f", "lavfi", "-i", "testsrc=size=640x360:rate=25", "-c:v", "mpeg2video", "-q:v", "2", "-f", "mpegts", "pipe:1"}
	done := make(chan bool, 1)
	r := httptest.NewRequest("GET", "/x", nil)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		wrote, _ := runFFmpeg(&brokenWriter{ResponseRecorder: *httptest.NewRecorder()}, r.WithContext(ctx), "test", 0, args, nil)
		done <- wrote
	}()
	select {
	case wrote := <-done:
		if !wrote {
			t.Fatal("reported as not started: it would be tried again")
		}
	case <-time.After(8 * time.Second):
		t.Fatal("ffmpeg still running although its output is gone")
	}
}

// Tone mapping the GPU failed once on a file is not tried again at every seek.
func TestTonemapNotRetried(t *testing.T) {
	p := New()
	if !p.tonemaps(movie, true) || p.tonemaps(movie, false) {
		t.Fatal("tone mapping follows the file's HDR")
	}
	p.noTonemap.Store(trackKey(movie), true)
	if p.tonemaps(movie, true) {
		t.Fatal("tone mapping tried again after a failure")
	}
}
