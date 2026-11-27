package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"kinoria/internal/store"
)

// Sauvegarde et restauration (phase 4.5), depuis l'administration.

// maxBackup : taille maximale d'une sauvegarde envoyée (le catalogue complet tient largement dedans).
const maxBackup = 4 << 30

// backup : GET /api/admin/backup — télécharge une copie de toute la base (comptes, profils, listes, historique,
// réglages ; elle contient donc les identifiants du fournisseur et la clé TMDb).
func (s *Server) backup(w http.ResponseWriter, r *http.Request) {
	dir, err := os.MkdirTemp("", "kinoria-sauvegarde-")
	if err != nil {
		fail(w, err)
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "kinoria.db")
	if err := s.st.Backup(r.Context(), path); err != nil {
		fail(w, err)
		return
	}
	f, err := os.Open(path) // #nosec G304 -- fichier créé ci-dessus dans un dossier temporaire
	if err != nil {
		fail(w, err)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		fail(w, err)
		return
	}
	name := fmt.Sprintf("kinoria-sauvegarde-%s.db", time.Now().Format("2006-01-02"))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

// restore : POST /api/admin/restore (corps : le fichier de sauvegarde) — remplace toutes les données.
func (s *Server) restore(w http.ResponseWriter, r *http.Request) {
	dir, err := os.MkdirTemp("", "kinoria-restauration-")
	if err != nil {
		fail(w, err)
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "sauvegarde.db")
	f, err := os.Create(path) // #nosec G304 -- fichier temporaire créé ici
	if err != nil {
		fail(w, err)
		return
	}
	_, err = io.Copy(f, http.MaxBytesReader(w, r.Body, maxBackup))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		http.Error(w, "envoi de la sauvegarde interrompu : "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.st.Restore(r.Context(), path); err != nil {
		if errors.Is(err, store.ErrBadBackup) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		fail(w, err)
		return
	}
	// Données remplacées : réglages relus, caches vidés.
	if err := s.app.Reload(r.Context()); err != nil {
		fail(w, err)
		return
	}
	s.mu.Lock()
	s.cache, s.featuredIDs = map[string]cached{}, nil
	s.mu.Unlock()
	s.hidden.mu.Lock()
	s.hidden.m = nil
	s.hidden.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}
