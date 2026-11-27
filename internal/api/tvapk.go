package api

import (
	"net/http"
	"os"
	"time"
)

// tvAPKPaths : emplacements de l'application Kinoria TV embarquée (image Docker : /tv ; développement : dist-tv/).
var tvAPKPaths = []string{"/tv/kinoria-tv.apk", "dist-tv/kinoria-tv.apk"}

// tvAPK renvoie le fichier de l'application TV embarquée, s'il y en a une.
func tvAPK() (string, os.FileInfo) {
	for _, p := range tvAPKPaths {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Size() > 0 {
			return p, fi
		}
	}
	return "", nil
}

// tvApp : GET /kinoria-tv.apk — l'application Kinoria TV, sans connexion : une TV l'installe avec l'application
// Downloader (Fire TV) en saisissant cette adresse. Elle ne contient aucun secret : l'adresse du serveur et la session
// se saisissent dans l'application.
func (s *Server) tvApp(w http.ResponseWriter, r *http.Request) {
	path, fi := tvAPK()
	if path == "" {
		http.Error(w, "Cette installation de Kinoria ne contient pas l'application TV.", http.StatusNotFound)
		return
	}
	f, err := os.Open(path) // #nosec G304 -- chemins fixes (tvAPKPaths)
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

// tvAppInfo décrit l'application TV embarquée pour le tableau de bord (nil s'il n'y en a pas).
func tvAppInfo() map[string]any {
	_, fi := tvAPK()
	if fi == nil {
		return nil
	}
	return map[string]any{"size": fi.Size(), "built": fi.ModTime().UTC().Format(time.RFC3339)}
}
