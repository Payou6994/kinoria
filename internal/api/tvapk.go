package api

import (
	"net/http"
	"os"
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
