package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"bingarr/internal/dispatcharr"
	"bingarr/internal/store"
)

// Un même film est souvent publié plusieurs fois par le fournisseur (catégorie « 4K DOLBY VISION », catégories de genre…).
// Bingarr lit ces sources, en déduit une qualité et laisse choisir la version ; Dispatcharr lit celle demandée (?stream_id=).

// sourcesTTL : la liste vient de la base de Dispatcharr ; les fiches techniques (appel au fournisseur) restent valables.
const sourcesTTL = 7 * 24 * time.Hour

// maxSourceTech : nombre maximal de fiches techniques demandées par film (une par source).
const maxSourceTech = 6

type movieSource struct {
	dispatcharr.Provider
	Tech    dispatcharr.Tech `json:"tech"`
	HasTech bool             `json:"hasTech"`
}

// sourceView est ce que voit l'interface : une version du film, identifiée par sa relation Dispatcharr.
type sourceView struct {
	ID         int64    `json:"id"`
	Label      string   `json:"label"`
	Resolution string   `json:"resolution,omitempty"`
	HDR        string   `json:"hdr,omitempty"`
	Flags      []string `json:"flags,omitempty"` // VOSTFR, MULTI…
	Container  string   `json:"container"`
	Category   string   `json:"category,omitempty"`
	Bitrate    int      `json:"bitrate,omitempty"`
	Default    bool     `json:"default,omitempty"`
	rank       int
}

// loadSources renvoie les sources d'un film avec leur fiche technique, depuis le cache ou Dispatcharr.
// Appelé à l'ouverture d'un film ou au lancement de la lecture (demande de l'utilisateur).
func (s *Server) loadSources(ctx context.Context, t *store.Title, dc *dispatcharr.Client) ([]movieSource, error) {
	var cached []movieSource
	raw, at, err := s.st.Sources(ctx, t.ID)
	if err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &cached)
	}
	if !at.IsZero() && time.Since(at) < sourcesTTL && len(cached) > 0 {
		return cached, nil
	}
	provs, err := dc.MovieProviders(ctx, t.SourceID)
	if err != nil || len(provs) == 0 {
		if len(cached) > 0 {
			return cached, nil
		}
		return nil, err
	}
	known := map[int64]movieSource{}
	for _, c := range cached {
		known[c.RelationID] = c
	}
	out := make([]movieSource, 0, len(provs))
	fetched := 0
	for _, p := range provs {
		src := movieSource{Provider: p}
		if k, ok := known[p.RelationID]; ok && k.HasTech {
			src.Tech, src.HasTech = k.Tech, true
		} else if len(provs) > 1 && fetched < maxSourceTech {
			// Une seule source : inutile de la décrire pour choisir. Sinon, une fiche par source (mise en cache).
			fetched++
			if tc, err := dc.SourceTech(ctx, t.SourceID, p.RelationID); err == nil {
				src.Tech, src.HasTech = tc, true
			}
		}
		out = append(out, src)
	}
	if b, err := json.Marshal(out); err == nil {
		_ = s.st.SetSources(ctx, t.ID, string(b), time.Now())
	}
	return out, nil
}

var (
	words4K   = []string{"4K", "UHD", "2160"}
	words1080 = []string{"1080", "FHD", "FULL HD"}
	words720  = []string{"720"}
)

func hasAny(s string, words []string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// describe déduit la qualité d'une source : fiche technique d'abord, puis catégorie et nom chez le fournisseur.
func describe(src movieSource) sourceView {
	v := sourceView{ID: src.RelationID, Container: src.Extension, Category: src.Category, Bitrate: src.Tech.Bitrate}
	tc := src.Tech.Clean()
	text := " " + strings.ToUpper(src.Category+" "+src.Name) + " "
	v.Resolution = resolution(tc.Width, tc.Height)
	if v.Resolution == "" {
		switch {
		case hasAny(text, words4K):
			v.Resolution = "4K"
		case hasAny(text, words1080):
			v.Resolution = "1080p"
		case hasAny(text, words720):
			v.Resolution = "720p"
		}
	}
	v.HDR = tc.HDR
	switch {
	case hasAny(text, []string{"DOLBY VISION", " DV ", "DOVI"}):
		v.HDR = "Dolby Vision"
	case v.HDR == "" && strings.Contains(text, "HDR"):
		v.HDR = "HDR"
	}
	for _, f := range []string{"VOSTFR", "MULTI"} {
		if strings.Contains(text, f) {
			v.Flags = append(v.Flags, f)
		}
	}
	switch v.Resolution {
	case "4K":
		v.rank = 40
	case "1080p":
		v.rank = 30
	case "720p":
		v.rank = 20
	case "SD":
		v.rank = 10
	default:
		v.rank = 25 // inconnue : le plus souvent de la HD
	}
	parts := []string{}
	switch v.Resolution {
	case "":
		parts = append(parts, "Version standard")
	case "4K":
		parts = append(parts, "4K")
	case "SD":
		parts = append(parts, "SD")
	default:
		parts = append(parts, "HD "+v.Resolution)
	}
	if v.HDR != "" {
		parts = append(parts, v.HDR)
	}
	parts = append(parts, v.Flags...)
	v.Label = strings.Join(parts, " · ")
	return v
}

// sourceViews regroupe les sources de même qualité (souvent le même fichier publié dans plusieurs catégories),
// les classe de la meilleure à la moins bonne et marque la version lue par défaut.
func sourceViews(srcs []movieSource) []sourceView {
	byLabel := map[string]int{}
	var out []sourceView
	for _, src := range srcs {
		v := describe(src)
		if i, ok := byLabel[v.Label]; ok {
			// Même étiquette : on garde la source la mieux décrite (débit connu).
			if out[i].Bitrate == 0 && v.Bitrate > 0 {
				out[i] = v
			}
			continue
		}
		byLabel[v.Label] = len(out)
		out = append(out, v)
	}
	// Sources sans aucune indication de qualité : le plus souvent le fichier HD déjà listé, republié dans une
	// catégorie de genre. On ne les propose pas quand une version HD/SD identifiée existe.
	known := false
	for _, v := range out {
		if v.Resolution != "" && v.Resolution != "4K" && len(v.Flags) == 0 {
			known = true
		}
	}
	if known {
		kept := out[:0]
		for _, v := range out {
			if v.Resolution != "" || v.HDR != "" || len(v.Flags) > 0 {
				kept = append(kept, v)
			}
		}
		out = kept
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].rank > out[j].rank })
	if len(out) > 0 {
		out[defaultSource(out)].Default = true
	}
	return out
}

// defaultSource choisit la version la plus sûre à lire dans un navigateur : la meilleure sans Dolby Vision
// (couleurs faussées hors des appareils compatibles) et au plus en 1080p ; à défaut la meilleure disponible.
func defaultSource(views []sourceView) int {
	best := -1
	for i, v := range views {
		if v.HDR == "Dolby Vision" || v.Resolution == "4K" {
			continue
		}
		if best < 0 || v.rank > views[best].rank {
			best = i
		}
	}
	if best < 0 {
		best = 0
	}
	return best
}

// pickSource renvoie la source demandée (?source=<id de relation>) ou celle par défaut.
// ok est faux si les sources sont inconnues : Dispatcharr choisit alors lui-même.
func (s *Server) pickSource(r *http.Request, t *store.Title, dc *dispatcharr.Client) (movieSource, bool) {
	srcs, err := s.loadSources(r.Context(), t, dc)
	if err != nil || len(srcs) == 0 {
		return movieSource{}, false
	}
	want, _ := strconv.ParseInt(r.URL.Query().Get("source"), 10, 64)
	if want == 0 {
		for _, v := range sourceViews(srcs) {
			if v.Default {
				want = v.ID
			}
		}
	}
	for _, src := range srcs {
		if src.RelationID == want {
			return src, true
		}
	}
	return srcs[0], true
}

// movieTarget désigne le film à lire, avec la source choisie quand elle est connue.
func movieTarget(t *store.Title, src movieSource, ok bool) dispatcharr.Target {
	target := dispatcharr.Target{Kind: "movie", UUID: t.UUID}
	if ok {
		target.StreamID = src.StreamID
	}
	return target
}

// sources : GET /api/titles/{id}/sources — versions disponibles d'un film.
func (s *Server) sources(w http.ResponseWriter, r *http.Request) {
	t, dc, ok := s.playable(w, r)
	if !ok {
		return
	}
	srcs, err := s.loadSources(r.Context(), t, dc)
	if err != nil {
		fail(w, err)
		return
	}
	views := sourceViews(srcs)
	if views == nil {
		views = []sourceView{}
	}
	writeJSON(w, map[string]any{"sources": views})
}
