package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTVAppDownload(t *testing.T) {
	dir := t.TempDir()
	apk := filepath.Join(dir, "kinoria-tv.apk")
	saved := tvAPKPaths
	tvAPKPaths = []string{apk}
	t.Cleanup(func() { tvAPKPaths = saved })

	srv := newTestServer(t)
	anon := newClient(t, srv) // no session: the address must work from Downloader

	if code, body := anon.do("GET", "/kinoria-tv.apk", ""); code != 404 || !strings.Contains(body, "application TV") {
		t.Fatalf("without APK: %d %q", code, body)
	}
	if err := os.WriteFile(apk, []byte("PK\x03\x04 faux apk"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, body := anon.do("GET", "/kinoria-tv.apk", ""); code != 200 || !strings.HasPrefix(body, "PK") {
		t.Fatalf("with APK: %d %q", code, body)
	}
	if info := tvAppInfo(); info == nil || info["size"].(int64) == 0 {
		t.Fatalf("dashboard info: %v", info)
	}
}
