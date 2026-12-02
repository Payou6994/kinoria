package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"kinoria/internal/catalog"
	"kinoria/internal/source"
	"kinoria/internal/store"
)

// Un même film est souvent publié plusieurs fois par le fournisseur (catégorie « 4K DOLBY VISION », catégories de genre…).
// Kinoria lit ces sources, en déduit une qualité et laisse choisir la version ; chaque version est un flux à part.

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
	Audio      string   `json:"audio,omitempty"` // « Dolby TrueHD Atmos 7.1 », « Dolby Digital 5.1 »…
	Flags      []string `json:"flags,omitempty"` // VOSTFR, MULTI…
	Container  string   `json:"container"`
	Category   string   `json:"category,omitempty"`
	Bitrate    int      `json:"bitrate,omitempty"` // kb/s
	Default    bool     `json:"default,omitempty"`

	res, hdr, sound, channels int    // rangs de classement (plus grand = plus fidèle)
	duration                  int    // secondes, d'après la fiche (0 si inconnue)
	codec                     string // codec vidéo d'après la fiche (« hevc », « h264 »), vide si inconnu
	off                       bool   // durée très différente de celle du film : sans doute un autre film ou une version coupée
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

// hdrRank classe la dynamique d'image : Dolby Vision > HDR10+ > HDR10 > HLG > SDR.
func hdrRank(hdr string) int {
	switch hdr {
	case "Dolby Vision":
		return 5
	case "HDR10+":
		return 4
	case "HDR10", "HDR":
		return 3
	case "HLG":
		return 2
	}
	return 0
}

// audioName décrit le son d'une version et le classe : sans perte (TrueHD, DTS-HD MA) > E-AC3 > AC3 / DTS > AAC.
// Atmos passe devant son format de base.
func audioName(codec, profile string) (string, int) {
	p := strings.ToLower(profile)
	var name string
	var rank int
	switch codec {
	case "truehd":
		name, rank = "Dolby TrueHD", 8
	case "dts":
		switch {
		case strings.Contains(p, "dts:x") || strings.Contains(p, "dts-x"):
			name, rank = "DTS:X", 9
		case strings.Contains(p, "ma"):
			name, rank = "DTS-HD MA", 8
		case strings.Contains(p, "hd"):
			name, rank = "DTS-HD", 5
		default:
			name, rank = "DTS", 4
		}
	case "flac", "alac", "pcm_s16le", "pcm_s24le", "pcm_bluray":
		name, rank = "PCM / FLAC", 7
	case "eac3":
		name, rank = "Dolby Digital Plus", 5
	case "ac3":
		name, rank = "Dolby Digital", 4
	case "aac":
		name, rank = "AAC", 2
	case "":
		return "", 0
	default:
		name, rank = strings.ToUpper(codec), 1
	}
	if strings.Contains(p, "atmos") {
		name, rank = name+" Atmos", rank+2
	}
	return name, rank
}

// channelsName : « 7.1 », « 5.1 », « stéréo »…
func channelsName(n int) string {
	switch {
	case n == 8:
		return "7.1"
	case n == 6:
		return "5.1"
	case n == 2:
		return "stéréo"
	case n == 1:
		return "mono"
	case n > 0:
		return strconv.Itoa(n) + " canaux"
	}
	return ""
}

// describe déduit la qualité d'une source : fiche technique d'abord, puis catégorie et nom chez le fournisseur.
func describe(ver movieSource, rules []catalog.Rule) sourceView {
	v := sourceView{ID: ver.ID, Container: ver.Container, Category: ver.Category, Bitrate: ver.Tech.Bitrate, duration: ver.Tech.Duration, codec: ver.Tech.Clean().VideoCodec}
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
	case v.HDR == "Dolby Vision":
	case hasAny(text, []string{"DOLBY VISION", " DV ", "DOVI"}):
		v.HDR = "Dolby Vision"
	case v.HDR == "" && strings.Contains(text, "HDR10+"):
		v.HDR = "HDR10+"
	case v.HDR == "" && strings.Contains(text, "HDR"):
		v.HDR = "HDR"
	}
	v.Flags = catalog.Labels(rules, ver.Category+" "+ver.Name)
	switch v.Resolution {
	case "4K":
		v.res = 40
	case "1080p":
		v.res = 30
	case "720p":
		v.res = 20
	case "SD":
		v.res = 10
	default:
		v.res = 25 // inconnue : le plus souvent de la HD
	}
	v.hdr = hdrRank(v.HDR)
	var name string
	name, v.sound = audioName(tc.AudioCodec, tc.AudioProfile)
	v.channels = tc.Channels
	v.Audio = strings.TrimSpace(name + " " + channelsName(tc.Channels))
	v.Label = v.baseLabel()
	return v
}

// baseLabel : définition, HDR et étiquettes (VOSTFR…). Le son et le débit ne s'ajoutent que pour distinguer
// deux versions qui auraient sinon le même libellé (voir distinguish).
func (v sourceView) baseLabel() string {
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
	return strings.Join(parts, " · ")
}

// closeBitrate : deux débits égaux à 5 % près (ou l'un inconnu).
func closeBitrate(a, b int) bool {
	if a == 0 || b == 0 {
		return true
	}
	d := a - b
	if d < 0 {
		d = -d
	}
	return d*20 <= max(a, b)
}

// same : même fichier publié deux fois (catégorie de genre…) : même image, même son, même débit à 5 % près.
func same(a, b sourceView) bool {
	return a.baseLabel() == b.baseLabel() && a.Container == b.Container && a.Audio == b.Audio && closeBitrate(a.Bitrate, b.Bitrate)
}

// better dit si a est plus fidèle que b : définition, puis HDR, puis débit (écart de plus de 5 %), puis son.
// Une version dont la durée ne correspond pas au film passe après les autres.
func better(a, b sourceView) bool {
	if a.off != b.off {
		return b.off
	}
	if a.res != b.res {
		return a.res > b.res
	}
	if a.hdr != b.hdr {
		return a.hdr > b.hdr
	}
	if !closeBitrate(a.Bitrate, b.Bitrate) {
		return a.Bitrate > b.Bitrate
	}
	if a.sound != b.sound {
		return a.sound > b.sound
	}
	return a.channels > b.channels
}

// sourceViews regroupe les sources identiques (souvent le même fichier publié dans plusieurs catégories),
// les classe de la plus fidèle à la moins fidèle et marque la version lue par défaut : la plus fidèle que
// l'appareil sait lire (voir deviceCaps). runtime est la durée du film chez TMDb en secondes (0 si inconnue) : le
// fournisseur publie parfois sous le même nom un autre film ou une version coupée, reconnaissable à sa durée.
func sourceViews(srcs []movieSource, rules []catalog.Rule, caps deviceCaps, runtime int) []sourceView {
	var out []sourceView
next:
	for _, ver := range srcs {
		v := describe(ver, rules)
		v.off = runtime > 0 && v.duration > 0 && (v.duration*10 < runtime*9 || v.duration*10 > runtime*11)
		if v.off {
			v.Label += " · " + durationLabel(v.duration)
		}
		for i := range out {
			if same(out[i], v) {
				// Même fichier : on garde la source la mieux décrite (débit connu).
				if out[i].Bitrate == 0 && v.Bitrate > 0 {
					out[i] = v
				}
				continue next
			}
		}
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
	sort.SliceStable(out, func(i, j int) bool { return better(out[i], out[j]) })
	distinguish(out)
	if len(out) > 0 {
		out[caps.pick(out)].Default = true
	}
	return out
}

// durationLabel : « 1 h 30 », « 52 min ».
func durationLabel(s int) string {
	h, m := s/3600, (s%3600+30)/60
	if m == 60 {
		h, m = h+1, 0
	}
	if h == 0 {
		return strconv.Itoa(m) + " min"
	}
	return strconv.Itoa(h) + " h " + strconv.Itoa(m/10) + strconv.Itoa(m%10)
}

// distinguish complète les libellés identiques par le son quand il diffère, puis par le débit, pour que le choix
// montre ce qui sépare les versions.
func distinguish(views []sourceView) {
	sounds := map[string]map[string]bool{} // libellé → sons différents parmi les versions qui le portent
	for _, v := range views {
		if sounds[v.Label] == nil {
			sounds[v.Label] = map[string]bool{}
		}
		sounds[v.Label][v.Audio] = true
	}
	for i := range views {
		if len(sounds[views[i].Label]) > 1 && views[i].Audio != "" {
			views[i].Label += " · " + views[i].Audio
		}
	}
	n := map[string]int{}
	for _, v := range views {
		n[v.Label]++
	}
	for i := range views {
		if n[views[i].Label] > 1 && views[i].Bitrate > 0 {
			views[i].Label += " · " + strings.Replace(strconv.FormatFloat(float64(views[i].Bitrate)/1000, 'f', 1, 64), ".", ",", 1) + " Mb/s"
		}
	}
}

// deviceCaps : ce que l'appareil sait lire. Sans indication, un navigateur : 1080p au plus, sans Dolby Vision
// (couleurs faussées hors des appareils compatibles). Les lecteurs natifs de Kinoria lisent tout (?best=1) ;
// un navigateur annonce le reste par ?caps=4k,dv.
type deviceCaps struct {
	all, uhd, dv bool
	noHEVC       bool // le navigateur ne lit pas le HEVC (?hevc=0) : une version H.264 évite le transcodage
}

func capsOf(r *http.Request) deviceCaps {
	q := r.URL.Query()
	if q.Get("best") == "1" {
		return deviceCaps{all: true}
	}
	c := deviceCaps{noHEVC: q.Get("hevc") == "0"}
	for _, k := range strings.Split(q.Get("caps"), ",") {
		switch strings.TrimSpace(k) {
		case "4k":
			c.uhd = true
		case "dv":
			c.dv = true
		}
	}
	return c
}

// allows dit si l'appareil lit cette version.
func (c deviceCaps) allows(v sourceView) bool {
	return c.all || (v.Resolution != "4K" || c.uhd) && (v.HDR != "Dolby Vision" || c.dv)
}

// pick rend l'index de la version par défaut parmi des versions déjà classées : la première que l'appareil lit,
// à défaut la plus fidèle (les versions de durée suspecte, classées en dernier, ne sont prises qu'en dernier recours).
// Un navigateur sans HEVC prend d'abord une version H.264 qu'il lit telle quelle, plutôt qu'un transcodage.
func (c deviceCaps) pick(views []sourceView) int {
	if c.noHEVC {
		for i, v := range views {
			if c.allows(v) && !v.off && v.codec != "" && v.codec != "hevc" {
				return i
			}
		}
	}
	for i, v := range views {
		if c.allows(v) && !v.off {
			return i
		}
	}
	for i, v := range views {
		if c.allows(v) {
			return i
		}
	}
	return 0
}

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
		runtime, _ := s.st.Runtime(r.Context(), t.ID)
		for _, v := range sourceViews(srcs, s.versionRules(), capsOf(r), runtime) {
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

// versioned : film ou série dont on peut choisir la version, avec une source configurée.
func (s *Server) versioned(w http.ResponseWriter, r *http.Request) (*store.Title, source.Source, bool) {
	t := s.getTitle(w, r)
	if t == nil {
		return nil, nil, false
	}
	src := s.app.Source()
	if src == nil {
		http.Error(w, "aucune source n'est configurée", http.StatusServiceUnavailable)
		return nil, nil, false
	}
	return t, src, true
}

// sources : GET /api/titles/{id}/sources — versions disponibles d'un film ou d'une série.
func (s *Server) sources(w http.ResponseWriter, r *http.Request) {
	t, src, ok := s.versioned(w, r)
	if !ok {
		return
	}
	srcs, err := s.loadSources(r.Context(), t, src)
	srcs = s.viewer(r).filterSources(srcs) // compte restreint : versions des catégories interdites retirées
	if err != nil {
		fail(w, err)
		return
	}
	runtime, _ := s.st.Runtime(r.Context(), t.ID)
	views := sourceViews(srcs, s.versionRules(), capsOf(r), runtime)
	if views == nil {
		views = []sourceView{}
	}
	for i := range views {
		views[i].Label, views[i].Audio = tr(r, views[i].Label), tr(r, views[i].Audio)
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
		if t.Kind == "series" {
			// Série : la fiche d'un épisode déjà en cache décrit la publication (aucun appel au fournisseur).
			if tc, ok := s.cachedEpisodeTech(ctx, t, st.Key); ok {
				ver.Tech, ver.HasTech = tc, true
			}
			out = append(out, ver)
			continue
		}
		if st.Tech != "" && json.Unmarshal([]byte(st.Tech), &ver.Tech) == nil {
			ver.HasTech = true
		} else if len(streams) > 1 && fetched < maxSourceTech {
			fetched++
			if tc, err := src.Tech(ctx, st.Key, 0); err == nil {
				ver.Tech, ver.HasTech = tc, true
				if b, err := json.Marshal(tc); err == nil {
					_ = s.st.SetStreamTech(ctx, st.Kind, st.Key, string(b))
					_ = s.st.RefreshQuality(ctx, t.ID, catalog.StreamQuality)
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
