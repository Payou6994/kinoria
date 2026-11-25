package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"kinoria/internal/app"
	"kinoria/internal/store"
	"kinoria/internal/xtream"
)

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(v); err != nil {
		http.Error(w, "JSON invalide", http.StatusBadRequest)
		return false
	}
	return true
}

// settingsView n'expose jamais les mots de passe (Dispatcharr, Xtream) ni la clé TMDb.
type settingsView struct {
	SourceKind             string   `json:"sourceKind"`
	XtreamURL              string   `json:"xtreamUrl"`
	XtreamUser             string   `json:"xtreamUser"`
	XtreamPasswordSet      bool     `json:"xtreamPasswordSet"`
	XtreamUserAgent        string   `json:"xtreamUserAgent"`
	MaxStreams             int      `json:"maxStreams"`
	ExcludeCategories      []string `json:"excludeCategories"`
	VersionRules           string   `json:"versionRules"`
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
	SourceKind          string   `json:"sourceKind"`
	XtreamURL           string   `json:"xtreamUrl"`
	XtreamUser          string   `json:"xtreamUser"`
	XtreamPassword      *string  `json:"xtreamPassword"`
	XtreamUserAgent     string   `json:"xtreamUserAgent"`
	MaxStreams          int      `json:"maxStreams"`
	ExcludeCategories   []string `json:"excludeCategories"`
	VersionRules        *string  `json:"versionRules"`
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
	cats := s.ExcludeCategories
	if cats == nil {
		cats = []string{}
	}
	return settingsView{
		SourceKind: s.SourceKind, XtreamURL: s.XtreamURL, XtreamUser: s.XtreamUser, XtreamPasswordSet: s.XtreamPassword != "",
		XtreamUserAgent: s.XtreamUserAgent, MaxStreams: s.MaxStreams, ExcludeCategories: cats, VersionRules: s.VersionRules,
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
		SourceKind: in.SourceKind, XtreamURL: in.XtreamURL, XtreamUser: in.XtreamUser, XtreamPassword: cur.XtreamPassword,
		XtreamUserAgent: in.XtreamUserAgent, MaxStreams: in.MaxStreams, VersionRules: cur.VersionRules,
		DispatcharrURL: in.DispatcharrURL, DispatcharrUser: in.DispatcharrUser, DispatcharrPassword: cur.DispatcharrPassword,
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
	if in.XtreamPassword != nil {
		next.XtreamPassword = *in.XtreamPassword
	}
	if in.VersionRules != nil {
		next.VersionRules = *in.VersionRules
	}
	if in.SourceKind == "" {
		next.SourceKind = cur.SourceKind
	}
	for _, c := range in.ExcludeCategories {
		if c = strings.TrimSpace(c); c != "" {
			next.ExcludeCategories = append(next.ExcludeCategories, c)
		}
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

func (s *Server) testXtream(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL       string `json:"url"`
		User      string `json:"user"`
		Password  string `json:"password"`
		UserAgent string `json:"userAgent"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	acc, err := s.app.TestXtream(r.Context(), in.URL, in.User, in.Password, in.UserAgent)
	if err != nil {
		writeJSON(w, testResult{Message: err.Error()})
		return
	}
	writeJSON(w, testResult{OK: true, Message: accountSummary(acc)})
}

// accountSummary : « compte actif · expire le 29/09/2027 · 1 connexion sur 2 ».
func accountSummary(a xtream.Account) string {
	parts := []string{"compte " + strings.ToLower(firstNonEmpty(a.Status, "actif"))}
	if a.Trial {
		parts = append(parts, "essai")
	}
	if !a.Expires.IsZero() {
		parts = append(parts, "expire le "+a.Expires.Local().Format("02/01/2006"))
	}
	if a.MaxConnections > 0 {
		parts = append(parts, fmt.Sprintf("%d connexion(s) active(s) sur %d", a.ActiveCons, a.MaxConnections))
	}
	return strings.Join(parts, " · ")
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// categoriesPreview : POST /api/admin/test/xtream/categories — catégories d'un compte pas encore enregistré
// (assistant de premier démarrage : le tri est choisi avant la première synchronisation).
func (s *Server) categoriesPreview(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL       string `json:"url"`
		User      string `json:"user"`
		Password  string `json:"password"`
		UserAgent string `json:"userAgent"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	movies, series, err := s.app.CategoriesFor(r.Context(), in.URL, in.User, in.Password, in.UserAgent)
	s.writeCategories(w, r, movies, series, err)
}

// categories : GET /api/admin/categories — catégories de la source Xtream, pour choisir celles à importer.
func (s *Server) categories(w http.ResponseWriter, r *http.Request) {
	movies, series, err := s.app.Categories(r.Context())
	s.writeCategories(w, r, movies, series, err)
}

func (s *Server) writeCategories(w http.ResponseWriter, r *http.Request, movies, series []string, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	type category struct {
		Name  string `json:"name"`
		Count int    `json:"count"` // titres importés (0 pour une catégorie exclue)
	}
	withCounts := func(kind string, names []string) []category {
		counts, _ := s.st.CategoryCounts(r.Context(), kind)
		out := make([]category, 0, len(names)+1)
		for _, n := range names {
			out = append(out, category{Name: n, Count: counts[n]})
		}
		// Publications hors de toute catégorie connue (voir xtream.NoCategory) : proposées comme une catégorie de plus.
		if n, ok := counts[xtream.NoCategory]; ok || slices.Contains(s.app.Settings().ExcludeCategories, xtream.NoCategory) {
			out = append(out, category{Name: xtream.NoCategory, Count: n})
		}
		return out
	}
	writeJSON(w, map[string]any{"movies": withCounts("movie", movies), "series": withCounts("series", series)})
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
		"enrich":           s.app.EnrichStatus(r.Context()),
		"dispatcharrReady": set.SourceReady(),
		"tmdbReady":        set.TMDBKey != "",
		"syncIntervalMin":  int(set.SyncInterval.Minutes()),
		"transcode":        s.hardware(),
		"sourceKind":       set.SourceKind,
		"account":          s.accountStatus(r),
		"streams":          map[string]int{"active": s.streams.active(), "max": s.app.StreamLimit(r.Context())},
	})
}

func (s *Server) adminSync(w http.ResponseWriter, r *http.Request) {
	if !s.app.Settings().SourceReady() {
		http.Error(w, "aucune source n'est configurée", http.StatusConflict)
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

// accountStatus : état du compte Xtream pour le tableau de bord (nil avec Dispatcharr).
func (s *Server) accountStatus(r *http.Request) any {
	acc, err := s.app.Account(r.Context())
	switch {
	case err != nil:
		return map[string]any{"error": err.Error()}
	case acc == nil:
		return nil
	}
	return map[string]any{"summary": accountSummary(*acc), "active": acc.ActiveCons, "max": acc.MaxConnections, "expires": acc.Expires}
}
