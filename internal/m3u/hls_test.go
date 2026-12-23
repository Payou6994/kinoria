package m3u

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// An HLS channel is read through the address guard: the playlist's own host plays; a playlist from
// the Internet does not reach the server's network, whether by its entry or by the segments it lists.
func TestHLSAddressesGuarded(t *testing.T) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg absent")
	}
	dir := t.TempDir()
	cmd := exec.Command(bin, "-v", "error", "-f", "lavfi", "-i", "sine=duration=4", "-c:a", "aac", "-f", "hls", "-hls_time", "2",
		"-hls_list_size", "0", filepath.Join(dir, "ch.m3u8"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("test channel not made: %v %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "ch.m3u8")); err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	files := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.FileServer(http.Dir(dir)).ServeHTTP(w, r)
	})
	plain, secure := httptest.NewServer(files), httptest.NewTLSServer(files)
	defer plain.Close()
	defer secure.Close()
	for _, srv := range []*httptest.Server{plain, secure} {
		// ffmpeg refuses the test certificate: https is played through the proxy in internal/source's tests.
		if srv == plain {
			resp, err := New(srv.URL+"/liste.m3u", "").openHLS(context.Background(), srv.URL+"/ch.m3u8")
			if err != nil {
				t.Fatalf("own host: %v", err)
			}
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if len(b) < 188 || !bytes.HasPrefix(b, []byte{0x47}) {
				t.Fatalf("own host: %d bytes, not a TS stream", len(b))
			}
		}
		hits.Store(0)
		if resp, err := New("http://203.0.113.7/liste.m3u", "").openHLS(context.Background(), srv.URL+"/ch.m3u8"); err == nil {
			resp.Body.Close()
			t.Fatalf("%s read for a playlist from the Internet", srv.URL)
		}
		if hits.Load() != 0 {
			t.Fatalf("%s reached for a playlist from the Internet", srv.URL)
		}
	}
}
