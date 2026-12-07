package api

import (
	"os"
	"path/filepath"
	"testing"
)

// The embedded app's version is read next to it; without the file, no update is offered.
func TestTVAppVersion(t *testing.T) {
	dir := t.TempDir()
	apk := filepath.Join(dir, "kinoria-tv.apk")
	if err := os.WriteFile(apk, []byte("apk"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := tvAPKPaths
	tvAPKPaths = []string{apk}
	defer func() { tvAPKPaths = old }()
	if _, _, _, ok := tvAppVersion(); ok {
		t.Fatal("version without kinoria-tv.json")
	}
	if err := os.WriteFile(filepath.Join(dir, "kinoria-tv.json"), []byte(`{"version":"1.3.0-5","code":490500}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if v, code, size, ok := tvAppVersion(); !ok || v != "1.3.0-5" || code != 490500 || size != 3 {
		t.Fatalf("version: %q %d %d %v", v, code, size, ok)
	}
}
