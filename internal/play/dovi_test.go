package play

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The Dolby Vision description of the file survives the conversion for browsers and the HLS segmenting: ffmpeg's MP4
// muxer drops it unless it is told otherwise, and the picture was then announced as plain HDR10.
func TestRemuxKeepsDolbyVision(t *testing.T) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg absent")
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(filepath.Join("..", "patterns", "files"))))
	defer srv.Close()
	var out, stderr bytes.Buffer
	cmd := exec.Command(bin, RemuxArgs(srv.URL+"/picture-dv.mp4", 0, 0, AudioOut(0))...)
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	if dvConfig(trackHeader(out.Bytes())) == nil {
		t.Fatal("remux: Dolby Vision description lost")
	}
	dir := t.TempDir()
	if err := Segment(context.Background(), &out, dir, false, nil); err != nil {
		t.Fatal(err)
	}
	init, err := os.ReadFile(filepath.Join(dir, "init.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	if dvConfig(trackHeader(init)) == nil {
		t.Fatal("HLS: Dolby Vision description lost")
	}
	master, err := os.ReadFile(filepath.Join(dir, HLSMaster))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(master), `SUPPLEMENTAL-CODECS="dvh1.08.`) {
		t.Fatalf("Dolby Vision not announced:\n%s", master)
	}
}
