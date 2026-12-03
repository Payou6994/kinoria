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

// Backup and restore (phase 4.5), from the administration.

// maxBackup: maximum size of an uploaded backup (the full catalog fits in it with room to spare).
const maxBackup = 4 << 30

// backup: GET /api/admin/backup — downloads a copy of the whole database (accounts, profiles, lists, history,
// settings; it therefore contains the provider credentials and the TMDb key).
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
	f, err := os.Open(path) // #nosec G304 -- file created above in a temporary directory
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

// restore: POST /api/admin/restore (body: the backup file) — replaces all data.
func (s *Server) restore(w http.ResponseWriter, r *http.Request) {
	dir, err := os.MkdirTemp("", "kinoria-restauration-")
	if err != nil {
		fail(w, err)
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "sauvegarde.db")
	f, err := os.Create(path) // #nosec G304 -- temporary file created here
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
	// Data replaced: settings reloaded, caches cleared.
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
	// Accounts replaced: playback tokens and HLS sessions of the previous ones stop.
	s.tokens.revokeAll()
	s.hls.stopAll()
	w.WriteHeader(http.StatusNoContent)
}
