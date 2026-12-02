package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"kinoria/internal/app"
	"kinoria/internal/store"
	"kinoria/internal/xtream"
)

// Administration des sources (plusieurs fournisseurs, ticket #28). La source n° 1 est le compte réglé dans « Serveur »
// (assistant de premier démarrage) ; ici on ajoute, modifie, ordonne et retire les sources supplémentaires. Les mots
// de passe ne sont jamais renvoyés.

type providerView struct {
	ID          int64  `json:"id"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Host        string `json:"host"` // hôte seulement (une adresse M3U peut contenir des identifiants)
	URL         string `json:"url,omitempty"`
	Username    string `json:"username,omitempty"`
	PasswordSet bool   `json:"passwordSet"`
	UserAgent   string `json:"userAgent,omitempty"`
	MaxStreams  int    `json:"maxStreams,omitempty"`
	Enabled     bool   `json:"enabled"`
	Primary     bool   `json:"primary"`
	Titles      int    `json:"titles"`
	Channels    int    `json:"channels"`
	Account     string `json:"account,omitempty"` // état du compte (Xtream), sinon vide
	Error       string `json:"error,omitempty"`   // compte injoignable
}

func hostOf(raw string) string {
	if u, err := url.Parse(strings.TrimSpace(raw)); err == nil {
		return u.Host
	}
	return ""
}

// adminSources : GET /api/admin/sources — sources dans l'ordre de préférence.
func (s *Server) adminSources(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	set := s.app.Settings()
	type ranked struct {
		v   providerView
		pos int
	}
	var list []ranked
	if set.SourceReady() {
		list = append(list, ranked{providerView{ID: 1, Kind: "xtream", Name: tr(r, "Compte principal"), Host: hostOf(set.XtreamURL),
			Username: set.XtreamUser, PasswordSet: set.XtreamPassword != "", MaxStreams: set.MaxStreams, Enabled: true, Primary: true}, set.PrimaryPosition})
	}
	for _, x := range s.app.ExtraSources() {
		v := providerView{ID: x.ID, Kind: x.Kind, Name: x.Name, Host: hostOf(x.URL), Username: x.Username, PasswordSet: x.Password != "",
			UserAgent: x.UserAgent, MaxStreams: x.MaxStreams, Enabled: x.Enabled}
		if x.Kind == "xtream" {
			v.URL = x.URL
		}
		list = append(list, ranked{v, x.Position})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].pos != list[j].pos {
			return list[i].pos < list[j].pos
		}
		return list[i].v.ID < list[j].v.ID
	})
	out := make([]providerView, len(list))
	for i, l := range list {
		v := l.v
		lo, hi := store.KeyRange(v.ID)
		v.Titles, v.Channels, _ = s.st.SourceCounts(ctx, lo, hi)
		if v.Enabled && v.Kind == "xtream" {
			if acc, err := s.app.AccountFor(ctx, v.ID, false); err != nil {
				v.Error = tr(r, err.Error())
			} else if acc != nil {
				v.Account = tr(r, accountSummary(*acc))
			}
		}
		out[i] = v
	}
	writeJSON(w, out)
}

type sourceInput struct {
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	Username   string `json:"username"`
	Password   string `json:"password"` // vide : inchangé (même serveur seulement)
	UserAgent  string `json:"userAgent"`
	MaxStreams int    `json:"maxStreams"`
	Enabled    *bool  `json:"enabled"`
}

// validSource vérifie une source avant de l'enregistrer.
func validSource(x store.ExtraSource) error {
	if x.Kind != "xtream" && x.Kind != "m3u" {
		return errors.New("sorte de source inconnue (xtream ou m3u)")
	}
	if strings.TrimSpace(x.Name) == "" || len([]rune(x.Name)) > 40 {
		return errors.New("nom de la source requis (40 caractères au plus)")
	}
	u, err := url.Parse(strings.TrimSpace(x.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("adresse invalide (http:// ou https://)")
	}
	if x.Kind == "xtream" && (strings.TrimSpace(x.Username) == "" || x.Password == "") {
		return errors.New("utilisateur et mot de passe requis pour une source Xtream")
	}
	if x.MaxStreams < 0 || x.MaxStreams > 20 {
		return errors.New("connexions simultanées : entre 0 (celles du compte) et 20")
	}
	return nil
}

// createSource : POST /api/admin/sources — ajoute une source (placée en dernier), puis synchronise.
func (s *Server) createSource(w http.ResponseWriter, r *http.Request) {
	var in sourceInput
	if !readJSON(w, r, &in) {
		return
	}
	x := store.ExtraSource{Kind: in.Kind, Name: strings.TrimSpace(in.Name), URL: strings.TrimSpace(in.URL), Username: strings.TrimSpace(in.Username),
		Password: in.Password, UserAgent: strings.TrimSpace(in.UserAgent), MaxStreams: in.MaxStreams, Enabled: in.Enabled == nil || *in.Enabled,
		Position: len(s.app.Sources()) + 1}
	if err := validSource(x); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	id, err := s.st.SaveExtraSource(r.Context(), x)
	if err != nil {
		fail(w, err)
		return
	}
	s.sourcesChanged(r.Context(), w)
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, map[string]int64{"id": id})
}

// updateSource : PUT /api/admin/sources/{sid} — modifie une source supplémentaire.
func (s *Server) updateSource(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("sid"), 10, 64)
	if err != nil || id <= 1 {
		http.Error(w, "la source n° 1 se règle dans « Serveur »", http.StatusBadRequest)
		return
	}
	cur, err := s.st.ExtraSource(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	if cur == nil {
		http.NotFound(w, r)
		return
	}
	var in sourceInput
	if !readJSON(w, r, &in) {
		return
	}
	x := *cur
	x.Kind, x.Name, x.URL, x.Username = in.Kind, strings.TrimSpace(in.Name), strings.TrimSpace(in.URL), strings.TrimSpace(in.Username)
	x.UserAgent, x.MaxStreams = strings.TrimSpace(in.UserAgent), in.MaxStreams
	if in.Enabled != nil {
		x.Enabled = *in.Enabled
	}
	if in.Password != "" {
		x.Password = in.Password
	} else if !app.SameXtreamHost(cur.URL, x.URL) {
		// Le mot de passe enregistré ne part que vers le serveur pour lequel il a été donné.
		http.Error(w, app.ErrPasswordForOtherHost.Error(), http.StatusBadRequest)
		return
	}
	if err := validSource(x); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if _, err := s.st.SaveExtraSource(r.Context(), x); err != nil {
		fail(w, err)
		return
	}
	s.sourcesChanged(r.Context(), w)
	w.WriteHeader(http.StatusNoContent)
}

// deleteSource : DELETE /api/admin/sources/{sid} — retire une source supplémentaire et ce qui vient d'elle.
func (s *Server) deleteSource(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("sid"), 10, 64)
	if err != nil || id <= 1 {
		http.Error(w, "la source n° 1 ne se retire pas", http.StatusBadRequest)
		return
	}
	if err := s.st.DeleteExtraSource(r.Context(), id); err != nil {
		fail(w, err)
		return
	}
	s.sourcesChanged(r.Context(), w)
	s.invalidateRows()
	w.WriteHeader(http.StatusNoContent)
}

// moveSource : POST /api/admin/sources/{sid}/move {delta: -1|1} — change l'ordre de préférence.
func (s *Server) moveSource(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("sid"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var in struct {
		Delta int `json:"delta"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	order := s.app.Sources()
	ids := make([]int64, len(order))
	at := -1
	for i, e := range order {
		ids[i] = e.ID
		if e.ID == id {
			at = i
		}
	}
	to := at + in.Delta
	if at < 0 || to < 0 || to >= len(ids) || (in.Delta != 1 && in.Delta != -1) {
		http.Error(w, "déplacement impossible", http.StatusBadRequest)
		return
	}
	ids[at], ids[to] = ids[to], ids[at]
	if err := s.app.SetSourceOrder(r.Context(), ids); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// sourcesChanged recrée les clients des sources et relance une synchro.
func (s *Server) sourcesChanged(ctx context.Context, w http.ResponseWriter) {
	if err := s.app.ReloadSources(ctx); err != nil {
		fail(w, err)
		return
	}
	s.app.WakeSync()
}

// testSource : POST /api/admin/test/source — essaie une source avant de l'enregistrer (compte Xtream ou liste M3U).
func (s *Server) testSource(w http.ResponseWriter, r *http.Request) {
	var in sourceInput
	if !readJSON(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	switch in.Kind {
	case "xtream":
		if in.URL == "" || in.Username == "" || in.Password == "" {
			writeJSON(w, testResult{Message: tr(r, "adresse, utilisateur et mot de passe requis")})
			return
		}
		acc, err := xtream.New(xtream.Config{URL: in.URL, Username: in.Username, Password: in.Password, UserAgent: in.UserAgent}).Account(ctx)
		if err != nil {
			writeJSON(w, testResult{Message: tr(r, err.Error())})
			return
		}
		writeJSON(w, testResult{OK: true, Message: tr(r, accountSummary(acc))})
	case "m3u":
		n, err := s.app.TestM3U(ctx, in.URL, in.UserAgent)
		if err != nil {
			writeJSON(w, testResult{Message: tr(r, err.Error())})
			return
		}
		writeJSON(w, testResult{OK: true, Message: tr(r, strconv.Itoa(n)+" entrées dans la liste")})
	default:
		writeJSON(w, testResult{Message: tr(r, "sorte de source inconnue (xtream ou m3u)")})
	}
}
