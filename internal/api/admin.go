package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"bingarr/internal/app"
	"bingarr/internal/store"
)

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(v); err != nil {
		http.Error(w, "JSON invalide", http.StatusBadRequest)
		return false
	}
	return true
}

// settingsView n'expose jamais le mot de passe Dispatcharr ni la clé TMDb.
type settingsView struct {
	DispatcharrURL         string   `json:"dispatcharrUrl"`
	DispatcharrUser        string   `json:"dispatcharrUser"`
	DispatcharrPasswordSet bool     `json:"dispatcharrPasswordSet"`
	TMDBKeySet             bool     `json:"tmdbKeySet"`
	TMDBLanguage           string   `json:"tmdbLanguage"`
	SyncIntervalMinutes    int      `json:"syncIntervalMinutes"`
	ExcludeGenres          []string `json:"excludeGenres"`
}

// settingsInput : un secret absent (nil) reste inchangé, une chaîne vide l'efface.
type settingsInput struct {
	DispatcharrURL      string   `json:"dispatcharrUrl"`
	DispatcharrUser     string   `json:"dispatcharrUser"`
	DispatcharrPassword *string  `json:"dispatcharrPassword"`
	TMDBKey             *string  `json:"tmdbKey"`
	TMDBLanguage        string   `json:"tmdbLanguage"`
	SyncIntervalMinutes int      `json:"syncIntervalMinutes"`
	ExcludeGenres       []string `json:"excludeGenres"`
}

func view(s app.Settings) settingsView {
	ex := s.ExcludeGenres
	if ex == nil {
		ex = []string{}
	}
	return settingsView{
		DispatcharrURL: s.DispatcharrURL, DispatcharrUser: s.DispatcharrUser, DispatcharrPasswordSet: s.DispatcharrPassword != "",
		TMDBKeySet: s.TMDBKey != "", TMDBLanguage: s.TMDBLanguage, SyncIntervalMinutes: int(s.SyncInterval.Minutes()), ExcludeGenres: ex,
	}
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, view(s.app.Settings()))
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsInput
	if !readJSON(w, r, &in) {
		return
	}
	cur := s.app.Settings()
	next := app.Settings{
		SourceKind: cur.SourceKind, XtreamURL: cur.XtreamURL, XtreamUser: cur.XtreamUser, XtreamPassword: cur.XtreamPassword,
		XtreamUserAgent: cur.XtreamUserAgent,
		DispatcharrURL:  in.DispatcharrURL, DispatcharrUser: in.DispatcharrUser, DispatcharrPassword: cur.DispatcharrPassword,
		TMDBKey: cur.TMDBKey, TMDBLanguage: in.TMDBLanguage, SyncInterval: time.Duration(in.SyncIntervalMinutes) * time.Minute,
	}
	for _, g := range in.ExcludeGenres {
		if g = strings.TrimSpace(g); g != "" {
			next.ExcludeGenres = append(next.ExcludeGenres, g)
		}
	}
	if in.DispatcharrPassword != nil {
		next.DispatcharrPassword = *in.DispatcharrPassword
	}
	if in.TMDBKey != nil {
		next.TMDBKey = *in.TMDBKey
	}
	if err := s.app.Update(r.Context(), next); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.cache = map[string]cached{}
	s.mu.Unlock()
	writeJSON(w, view(s.app.Settings()))
}

type testResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

func (s *Server) testDispatcharr(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL      string `json:"url"`
		User     string `json:"user"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	movies, series, err := s.app.TestDispatcharr(r.Context(), in.URL, in.User, in.Password)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "unauthorized") {
			msg = "identifiants refusés par Dispatcharr"
		}
		writeJSON(w, testResult{Message: msg})
		return
	}
	writeJSON(w, testResult{OK: true, Message: formatCount(movies, "film") + " et " + formatCount(series, "série") + " visibles"})
}

func formatCount(n int, word string) string {
	s := strconv.Itoa(n) + " " + word
	if n > 1 {
		s += "s"
	}
	return s
}

func (s *Server) testTMDB(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key string `json:"key"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.app.TestTMDB(r.Context(), in.Key); err != nil {
		writeJSON(w, testResult{Message: err.Error()})
		return
	}
	writeJSON(w, testResult{OK: true, Message: "clé TMDb valide"})
}

func (s *Server) adminStatus(w http.ResponseWriter, r *http.Request) {
	counts, err := s.st.Counts(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	set := s.app.Settings()
	writeJSON(w, map[string]any{
		"titles":           counts,
		"sync":             s.app.Syncer.Status(),
		"trending":         s.app.TrendingStatus(),
		"dispatcharrReady": set.SourceReady(),
		"tmdbReady":        set.TMDBKey != "",
		"syncIntervalMin":  int(set.SyncInterval.Minutes()),
		"transcode":        s.hardware(),
	})
}

func (s *Server) adminSync(w http.ResponseWriter, r *http.Request) {
	if !s.app.Settings().SourceReady() {
		http.Error(w, "aucune source IPTV n'est configurée", http.StatusConflict)
		return
	}
	if s.app.Syncer.Status().Running {
		http.Error(w, "une synchronisation est déjà en cours", http.StatusConflict)
		return
	}
	s.app.WakeSync()
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	us, err := s.st.Users(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, us)
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var in struct {
		credentials
		IsAdmin bool `json:"isAdmin"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	u, err := s.st.CreateUser(r.Context(), in.Username, in.Password, in.IsAdmin)
	if userError(w, err) {
		return
	}
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, u)
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "uid")
	if !ok {
		http.Error(w, "id invalide", http.StatusBadRequest)
		return
	}
	var in struct {
		Password *string `json:"password"`
		IsAdmin  *bool   `json:"isAdmin"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.IsAdmin != nil && userError(w, s.st.SetAdmin(r.Context(), id, *in.IsAdmin)) {
		return
	}
	if in.Password != nil && userError(w, s.st.SetPassword(r.Context(), id, *in.Password)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "uid")
	if !ok {
		http.Error(w, "id invalide", http.StatusBadRequest)
		return
	}
	if id == currentUser(r).ID {
		http.Error(w, "vous ne pouvez pas supprimer votre propre compte", http.StatusConflict)
		return
	}
	if userError(w, s.st.DeleteUser(r.Context(), id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// userError traduit les erreurs métier des comptes en réponses HTTP ; renvoie true si une erreur a été écrite.
func userError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrWeakPassword), errors.Is(err, store.ErrBadUsername):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, store.ErrConflict):
		http.Error(w, "cet identifiant existe déjà", http.StatusConflict)
	case errors.Is(err, store.ErrLastAdmin):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		fail(w, err)
	}
	return true
}
