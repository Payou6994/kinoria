package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"kinoria/internal/catalog"
	"kinoria/internal/source"
	"kinoria/internal/store"
)

// Un même film est souvent publié plusieurs fois par le fournisseur (catégorie « 4K DOLBY VISION », catégories de genre…).
// Kinoria lit ces sources, en déduit une qualité et laisse choisir la version ; chaque version est un flux à part.

// sourcesTTL : durée de validité des versions en cache ; les fiches techniques (appel au fournisseur) restent valables.
const sourcesTTL = 7 * 24 * time.Hour

// maxSourceTech : nombre maximal de fiches techniques demandées par film (une par source).
const maxSourceTech = 6

type movieSource struct {
	source.Version
	Tech    source.Tech `json:"tech"`
	HasTech bool        `json:"hasTech"`
}

// sourceView est ce que voit l'interface : une version du film, identifiée par son stream_id chez la source.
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

// loadSources renvoie les versions d'un film avec leur fiche technique.
// Appelé à l'ouverture d'un film ou au lancement de la lecture (demande de l'utilisateur).
func (s *Server) loadSources(ctx context.Context, t *store.Title, src source.Source) ([]movieSource, error) {
	return s.streamSources(ctx, t, src)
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
func describe(ver movieSource, rules []catalog.Rule) sourceView {
	v := sourceView{ID: ver.ID, Container: ver.Container, Category: ver.Category, Bitrate: ver.Tech.Bitrate}
	tc := ver.Tech.Clean()
	text := " " + strings.ToUpper(ver.Category+" "+ver.Name) + " "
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
	v.Flags = catalog.Labels(rules, ver.Category+" "+ver.Name)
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
// les classe de la meilleure à la moins bonne et marque la version lue par défaut (la meilleure si best).
func sourceViews(srcs []movieSource, rules []catalog.Rule, best bool) []sourceView {
	byLabel := map[string]int{}
	var out []sourceView
	for _, ver := range srcs {
		v := describe(ver, rules)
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
		i := 0
		if !best {
			i = defaultSource(out)
		}
		out[i].Default = true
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

// wantsBest : le client lit tout (?best=1, lecteur natif de Kinoria TV) ; la version par défaut est alors la
// meilleure, 4K et Dolby Vision comprises.
func wantsBest(r *http.Request) bool { return r.URL.Query().Get("best") == "1" }

// pickSource renvoie la source demandée (?source=<id de relation>) ou celle par défaut.
// ok est faux si les sources sont inconnues.
func (s *Server) pickSource(r *http.Request, t *store.Title, src source.Source) (movieSource, bool) {
	srcs, err := s.loadSources(r.Context(), t, src)
	srcs = s.viewer(r).filterSources(srcs) // compte restreint : versions des catégories interdites retirées
	if err != nil || len(srcs) == 0 {
		return movieSource{}, false
	}
	want, _ := strconv.ParseInt(r.URL.Query().Get("source"), 10, 64)
	if want == 0 {
		for _, v := range sourceViews(srcs, s.versionRules(), wantsBest(r)) {
			if v.Default {
				want = v.ID
			}
		}
	}
	for _, ver := range srcs {
		if ver.ID == want {
			return ver, true
		}
	}
	return srcs[0], true
}

// movieTarget désigne le film à lire, avec la source choisie quand elle est connue.
func movieTarget(src source.Source, t *store.Title, ver movieSource, ok bool) source.Ref {
	// Chaque version est un flux à part entière (stream_id + extension).
	return source.Ref{Kind: "movie", ID: ver.StreamID, Container: ver.Container}
}

// sources : GET /api/titles/{id}/sources — versions disponibles d'un film.
func (s *Server) sources(w http.ResponseWriter, r *http.Request) {
	t, src, ok := s.playable(w, r)
	if !ok {
		return
	}
	srcs, err := s.loadSources(r.Context(), t, src)
	srcs = s.viewer(r).filterSources(srcs) // compte restreint : versions des catégories interdites retirées
	if err != nil {
		fail(w, err)
		return
	}
	views := sourceViews(srcs, s.versionRules(), wantsBest(r))
	if views == nil {
		views = []sourceView{}
	}
	writeJSON(w, map[string]any{"sources": views})
}

// streamSources : versions d'un film regroupées par Kinoria, lues dans la table streams.
// Les fiches techniques (appel au fournisseur) ne sont demandées que s'il y a un choix à faire, puis gardées.
func (s *Server) streamSources(ctx context.Context, t *store.Title, src source.Source) ([]movieSource, error) {
	streams, err := s.st.Streams(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	out := make([]movieSource, 0, len(streams))
	fetched := 0
	for _, st := range streams {
		ver := movieSource{Version: source.Version{
			ID: st.Key, StreamID: strconv.FormatInt(st.Key, 10), Container: st.Container, Category: st.Category, Name: st.Name,
		}}
		if st.Tech != "" && json.Unmarshal([]byte(st.Tech), &ver.Tech) == nil {
			ver.HasTech = true
		} else if len(streams) > 1 && fetched < maxSourceTech {
			fetched++
			if tc, err := src.Tech(ctx, st.Key, 0); err == nil {
				ver.Tech, ver.HasTech = tc, true
				if b, err := json.Marshal(tc); err == nil {
					_ = s.st.SetStreamTech(ctx, st.Kind, st.Key, string(b))
				}
			}
		}
		out = append(out, ver)
	}
	return out, nil
}

// versionRules renvoie les règles d'étiquettes de version réglées en administration.
func (s *Server) versionRules() []catalog.Rule {
	rules, _ := catalog.ParseRules(s.app.Settings().VersionRules) // déjà validées à l'enregistrement
	return rules
}
