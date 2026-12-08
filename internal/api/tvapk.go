package api

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"
)

// tvAPKPaths: locations of the embedded Kinoria TV app (Docker image: /tv; development: dist-tv/).
var tvAPKPaths = []string{"/tv/kinoria-tv.apk", "dist-tv/kinoria-tv.apk"}

// tvAPK returns the file of the embedded TV app, if there is one.
func tvAPK() (string, os.FileInfo) {
	for _, p := range tvAPKPaths {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Size() > 0 {
			return p, fi
		}
	}
	return "", nil
}

// tvApp: GET /kinoria-tv.apk — the Kinoria TV app, without signing in: a TV installs it with the Downloader
// app (Fire TV) by typing this address. It contains no secret: the server address and the session are
// entered in the app.
func (s *Server) tvApp(w http.ResponseWriter, r *http.Request) {
	path, fi := tvAPK()
	if path == "" {
		http.Error(w, "Cette installation de Kinoria ne contient pas l'application TV.", http.StatusNotFound)
		return
	}
	f, err := os.Open(path) // #nosec G304 -- fixed paths (tvAPKPaths)
	if err != nil {
		fail(w, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("Content-Disposition", `attachment; filename="kinoria-tv.apk"`)
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "kinoria-tv.apk", fi.ModTime(), f)
}

// tvAppInfo describes the embedded TV app for the dashboard (nil if there is none).
func tvAppInfo() map[string]any {
	_, fi := tvAPK()
	if fi == nil {
		return nil
	}
	return map[string]any{"size": fi.Size(), "built": fi.ModTime().UTC().Format(time.RFC3339)}
}

// tvAppVersion: version of the embedded TV app, written next to it when the image is built (kinoria-tv.json, read
// from the APK's manifest). ok is false without an app or without that file (older images, development).
func tvAppVersion() (version string, code int64, size int64, ok bool) {
	path, fi := tvAPK()
	if path == "" {
		return "", 0, 0, false
	}
	b, err := os.ReadFile(strings.TrimSuffix(path, ".apk") + ".json") // #nosec G304 -- next to a fixed path (tvAPKPaths)
	if err != nil {
		return "", 0, 0, false
	}
	var v struct {
		Version string `json:"version"`
		Code    int64  `json:"code"`
	}
	if json.Unmarshal(b, &v) != nil || v.Code <= 0 {
		return "", 0, 0, false
	}
	return v.Version, v.Code, fi.Size(), true
}

// tvAppUpdate: GET /api/apps/tv — version of the TV app this server carries (ticket #239): an older app offers to
// update itself from /kinoria-tv.apk. 404 when the server carries none, or does not know its version.
func (s *Server) tvAppUpdate(w http.ResponseWriter, r *http.Request) {
	version, code, size, ok := tvAppVersion()
	if !ok {
		http.Error(w, "Cette installation de Kinoria ne contient pas l'application TV.", http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]any{"version": version, "code": code, "size": size})
}
