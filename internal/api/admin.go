package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"kinoria/internal/app"
	"kinoria/internal/play"
	"kinoria/internal/store"
	"kinoria/internal/xtream"
)

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	// Body read in 15 s at most: a slow connection does not keep the server busy (public routes included).
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(15 * time.Second))
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(v); err != nil {
		http.Error(w, "JSON invalide", http.StatusBadRequest)
		return false
	}
	return true
}

// settingsView never exposes the Xtream password or the TMDb key.
type settingsView struct {
	XtreamURL           string   `json:"xtreamUrl"`
	XtreamUser          string   `json:"xtreamUser"`
	XtreamPasswordSet   bool     `json:"xtreamPasswordSet"`
	XtreamUserAgent     string   `json:"xtreamUserAgent"`
	MaxStreams          int      `json:"maxStreams"`
	ExcludeCategories   []string `json:"excludeCategories"`
	VersionRules        string   `json:"versionRules"`
	TMDBKeySet          bool     `json:"tmdbKeySet"`
	TMDBLanguage        string   `json:"tmdbLanguage"`
	SyncIntervalMinutes int      `json:"syncIntervalMinutes"`
	ExcludeGenres       []string `json:"excludeGenres"`
	GuideURL            string   `json:"guideUrl"`
}

// settingsInput: a missing secret (nil) stays unchanged, an empty string erases it.
type settingsInput struct {
	XtreamURL           string   `json:"xtreamUrl"`
	XtreamUser          string   `json:"xtreamUser"`
	XtreamPassword      *string  `json:"xtreamPassword"`
	XtreamUserAgent     string   `json:"xtreamUserAgent"`
	MaxStreams          int      `json:"maxStreams"`
	ExcludeCategories   []string `json:"excludeCategories"`
	VersionRules        *string  `json:"versionRules"`
	TMDBKey             *string  `json:"tmdbKey"`
	TMDBLanguage        string   `json:"tmdbLanguage"`
	SyncIntervalMinutes int      `json:"syncIntervalMinutes"`
	ExcludeGenres       []string `json:"excludeGenres"`
	GuideURL            *string  `json:"guideUrl"` // missing: unchanged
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
		XtreamURL: s.XtreamURL, XtreamUser: s.XtreamUser, XtreamPasswordSet: s.XtreamPassword != "",
		XtreamUserAgent: s.XtreamUserAgent, MaxStreams: s.MaxStreams, ExcludeCategories: cats, VersionRules: s.VersionRules,
		TMDBKeySet: s.TMDBKey != "", TMDBLanguage: s.TMDBLanguage, SyncIntervalMinutes: int(s.SyncInterval.Minutes()), ExcludeGenres: ex,
		GuideURL: maskURL(s.GuideURL),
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
		XtreamURL: in.XtreamURL, XtreamUser: in.XtreamUser, XtreamPassword: cur.XtreamPassword,
		XtreamUserAgent: in.XtreamUserAgent, MaxStreams: in.MaxStreams, VersionRules: cur.VersionRules,
		TMDBKey: cur.TMDBKey, TMDBLanguage: in.TMDBLanguage, SyncInterval: time.Duration(in.SyncIntervalMinutes) * time.Minute,
		GuideURL: cur.GuideURL,
	}
	// Address sent back masked as is: keep the stored one (credentials included).
	if in.GuideURL != nil && *in.GuideURL != maskURL(cur.GuideURL) {
		next.GuideURL = *in.GuideURL
	}
	for _, g := range in.ExcludeGenres {
		if g = strings.TrimSpace(g); g != "" {
			next.ExcludeGenres = append(next.ExcludeGenres, g)
		}
	}
	if in.XtreamPassword != nil {
		next.XtreamPassword = *in.XtreamPassword
	} else if cur.XtreamPassword != "" && !app.SameXtreamHost(in.XtreamURL, cur.XtreamURL) {
		// Another server: the stored password is not sent there unless typed again.
		http.Error(w, app.ErrPasswordForOtherHost.Error(), http.StatusBadRequest)
		return
	}
	if in.VersionRules != nil {
		next.VersionRules = *in.VersionRules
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
	s.cache, s.featuredIDs = map[string]cached{}, nil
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
		writeJSON(w, testResult{Message: tr(r, err.Error())})
		return
	}
	writeJSON(w, testResult{OK: true, Message: tr(r, accountSummary(acc))})
}

// accountSummary: "compte actif · expire le 29/09/2027 · 1 connexion sur 2".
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

// categoriesPreview: POST /api/admin/test/xtream/categories — categories of an account not saved yet
// (first-run wizard: the selection is chosen before the first sync).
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
	movies, series, live, err := s.app.CategoriesFor(r.Context(), in.URL, in.User, in.Password, in.UserAgent)
	s.writeCategories(w, r, movies, series, live, err)
}

// categories: GET /api/admin/categories — categories of the Xtream source, to choose which ones to import.
func (s *Server) categories(w http.ResponseWriter, r *http.Request) {
	movies, series, live, err := s.app.Categories(r.Context())
	s.writeCategories(w, r, movies, series, live, err)
}

func (s *Server) writeCategories(w http.ResponseWriter, r *http.Request, movies, series, live []string, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	type category struct {
		Name  string `json:"name"`
		Count int    `json:"count"` // imported titles (0 for an excluded category)
	}
	withCounts := func(kind string, names []string) []category {
		var counts map[string]int
		if kind == "live" {
			counts, _ = s.st.ChannelCategoryCounts(r.Context())
		} else {
			counts, _ = s.st.CategoryCounts(r.Context(), kind)
		}
		out := make([]category, 0, len(names)+1)
		for _, n := range names {
			out = append(out, category{Name: n, Count: counts[n]})
		}
		// Publications outside any known category (see xtream.NoCategory): offered as one more category.
		if n, ok := counts[xtream.NoCategory]; ok || slices.Contains(s.app.Settings().ExcludeCategories, xtream.NoCategory) {
			out = append(out, category{Name: xtream.NoCategory, Count: n})
		}
		return out
	}
	writeJSON(w, map[string]any{"movies": withCounts("movie", movies), "series": withCounts("series", series), "live": withCounts("live", live)})
}

func (s *Server) testTMDB(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key string `json:"key"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.app.TestTMDB(r.Context(), in.Key); err != nil {
		writeJSON(w, testResult{Message: tr(r, err.Error())})
		return
	}
	writeJSON(w, testResult{OK: true, Message: tr(r, "clé TMDb valide")})
}

func (s *Server) adminStatus(w http.ResponseWriter, r *http.Request) {
	counts, err := s.st.Counts(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	set := s.app.Settings()
	// Readable texts (errors, warnings, hardware) translated when sent; states keep the French.
	syncSt := s.app.Syncer.Status()
	syncSt.Phase, syncSt.Error = tr(r, syncSt.Phase), tr(r, syncSt.Error)
	if syncSt.Warnings != nil {
		ws := make([]string, len(syncSt.Warnings))
		for i, msg := range syncSt.Warnings {
			ws[i] = tr(r, msg)
		}
		syncSt.Warnings = ws
	}
	trending := s.app.TrendingStatus()
	trending.Error = tr(r, trending.Error)
	hw := s.hardware()
	hw.Message = tr(r, hw.Message)
	writeJSON(w, map[string]any{
		"titles":          counts,
		"sync":            syncSt,
		"trending":        trending,
		"enrich":          s.app.EnrichStatus(r.Context()),
		"sourceReady":     set.SourceReady(),
		"tmdbReady":       set.TMDBKey != "",
		"syncIntervalMin": int(set.SyncInterval.Minutes()),
		"transcode":       hw,
		"account":         s.accountStatus(r),
		"tvApp":           tvAppInfo(),
		"streams":         map[string]int{"active": s.streams.active(), "max": s.app.StreamLimit(r.Context())},
		"relay":           play.Relay(),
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
	// ?purge=1: « Supprimer quand même », the deletion the previous sync suspended is confirmed for the next one.
	if r.URL.Query().Get("purge") == "1" {
		s.app.Syncer.ConfirmPurge()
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
		Password *string       `json:"password"`
		IsAdmin  *bool         `json:"isAdmin"`
		Rights   *store.Rights `json:"rights"`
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
	s.tokens.revoke(id) // account modified: its current playback tokens are no longer valid
	s.hls.stopUser(id, "")
	if in.Rights != nil {
		rt := *in.Rights
		if rt.MaxStreams < 0 || rt.MaxStreams > 20 {
			http.Error(w, "lectures simultanées : entre 0 (sans limite propre) et 20", http.StatusBadRequest)
			return
		}
		var cats []string
		for _, c := range rt.DeniedCategories {
			if c = strings.TrimSpace(c); c != "" {
				cats = append(cats, c)
			}
		}
		rt.DeniedCategories = cats
		if userError(w, s.st.SetRights(r.Context(), id, rt)) {
			return
		}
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
	s.tokens.revoke(id)
	s.hls.stopUser(id, "")
	w.WriteHeader(http.StatusNoContent)
}

// userError turns account business errors into HTTP responses; returns true if an error was written.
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

// accountStatus: Xtream account status for the dashboard (nil without a source).
func (s *Server) accountStatus(r *http.Request) any {
	acc, err := s.app.Account(r.Context())
	switch {
	case err != nil:
		return map[string]any{"error": tr(r, err.Error())}
	case acc == nil:
		return nil
	}
	return map[string]any{"summary": tr(r, accountSummary(*acc)), "active": acc.ActiveCons, "max": acc.MaxConnections, "expires": acc.Expires}
}

// secretParam: address parameters that carry a secret (provider XMLTV guides: username, password…).
var secretParam = regexp.MustCompile(`(?i)^(pass|password|pwd|token|key|api_?key|secret|username|user)$`)

// maskURL masks the secrets of an address before sending it to the UI: host password and values of
// sensitive parameters replaced by "***". The rest stays readable so the administrator can find their way.
func maskURL(raw string) string {
	u, err := url.Parse(raw)
	if raw == "" || err != nil {
		return raw
	}
	if _, has := u.User.Password(); has {
		u.User = url.UserPassword(u.User.Username(), "***")
	}
	q := u.Query()
	changed := false
	for k := range q {
		if secretParam.MatchString(k) {
			q.Set(k, "***")
			changed = true
		}
	}
	if changed {
		u.RawQuery = q.Encode()
	}
	return u.String()
}
