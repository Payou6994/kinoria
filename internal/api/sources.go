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

// The same movie is often published several times by the provider ("4K DOLBY VISION" category, genre categories…).
// Kinoria reads these sources, deduces a quality from them and lets the user choose the version; each version is a separate stream.

// maxSourceTech: maximum number of technical details requested per movie (one per source).
const maxSourceTech = 6

type movieSource struct {
	source.Version
	Tech    source.Tech `json:"tech"`
	HasTech bool        `json:"hasTech"`
}

// sourceView is what the UI sees: a version of the movie, identified by its stream_id at the source.
type sourceView struct {
	ID         int64    `json:"id"`
	Label      string   `json:"label"`
	Resolution string   `json:"resolution,omitempty"`
	HDR        string   `json:"hdr,omitempty"`
	Audio      string   `json:"audio,omitempty"` // "Dolby TrueHD Atmos 7.1", "Dolby Digital 5.1"…
	Flags      []string `json:"flags,omitempty"` // VOSTFR, MULTI…
	Container  string   `json:"container"`
	Category   string   `json:"category,omitempty"`
	Bitrate    int      `json:"bitrate,omitempty"` // kb/s
	// MeasuredBitrate: kb/s computed from the probed file size, 0 if the file was not checked or no size was given.
	MeasuredBitrate int `json:"measuredBitrate,omitempty"`
	// Verdict: what the checked file says against its name ("4k-ok", "hdr-ok", "fake-4k", "no-hdr", "low-bitrate").
	Verdict []string `json:"verdict,omitempty"`
	Default bool     `json:"default,omitempty"`

	res, hdr, sound, channels int    // ranking ranks (higher = more faithful)
	duration                  int    // seconds, from the details (0 if unknown)
	codec                     string // video codec from the details ("hevc", "h264"), empty if unknown
	dvProfile                 int    // Dolby Vision profile read from the file, 0 if unknown
	// pqBase: the stream itself signals HDR10 or HLG (colour transfer read by the provider or ffmpeg) while its name
	// says Dolby Vision. Profile 5 signals no transfer: such a version has a base layer any HDR screen shows.
	pqBase   bool
	checked  bool // the sheet comes from a probed file
	off      bool // duration very different from the movie's: probably another movie or a cut version
	lossless bool // lossless audio (TrueHD, DTS-HD MA, DTS:X, PCM, FLAC)
}

// loadSources returns the versions of a movie with their technical details.
// Called when a movie is opened or playback is started (user request).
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

// hdrRank ranks the picture's dynamic range: Dolby Vision > HDR10+ > HDR10 > HLG > SDR.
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

// audioName describes a version's audio and ranks it: lossless (TrueHD, DTS-HD MA) > E-AC3 > AC3 / DTS > AAC.
// Atmos goes ahead of its base format.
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

// losslessAudio tells whether the audio keeps the studio master bit for bit.
func losslessAudio(codec, profile string) bool {
	p := strings.ToLower(profile)
	switch codec {
	case "truehd", "flac", "alac", "pcm_s16le", "pcm_s24le", "pcm_bluray":
		return true
	case "dts":
		return strings.Contains(p, "ma") || strings.Contains(p, "dts:x") || strings.Contains(p, "dts-x")
	}
	return false
}

// channelsName: "7.1", "5.1", "stéréo"…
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

// describe deduces a source's quality: technical details first, then category and name at the provider.
func describe(ver movieSource, rules []catalog.Rule) sourceView {
	v := sourceView{ID: ver.ID, Container: ver.Container, Category: ver.Category, Bitrate: ver.Tech.Bitrate, duration: ver.Tech.Duration,
		codec: ver.Tech.Clean().VideoCodec, dvProfile: ver.Tech.DVProfile}
	tc := ver.Tech.Clean()
	text := " " + strings.ToUpper(ver.Category+" "+ver.Name) + " "
	// A checked sheet comes from the file itself: the name only promises, so it is not read for resolution or HDR.
	checked := tc.Checked != 0
	v.MeasuredBitrate = tc.MeasuredBitrate
	v.checked = checked
	v.Resolution = resolution(tc.Width, tc.Height)
	if v.Resolution == "" && !checked {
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
	v.pqBase = tc.HDR == "HDR10" || tc.HDR == "HDR10+" || tc.HDR == "HLG"
	if !checked && catalog.NamedHDR(text) {
		switch {
		case v.HDR == "Dolby Vision":
		case catalog.NamedDV(text):
			v.HDR = "Dolby Vision"
		case v.HDR == "" && strings.Contains(text, "HDR10+"):
			v.HDR = "HDR10+"
		case v.HDR == "":
			v.HDR = "HDR"
		}
	}
	verdict := catalog.Judge(tc, text)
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
		v.res = 25 // unknown: most often HD
	}
	if verdict.Fake4K {
		v.res = 30 // a 2160p frame without the bitrate of real 4K ranks as 1080p
	}
	v.hdr = hdrRank(v.HDR)
	if verdict.NoHDR {
		v.hdr = 0
	}
	for _, x := range []struct {
		on   bool
		name string
	}{{verdict.Real4K, "4k-ok"}, {verdict.RealHDR, "hdr-ok"}, {verdict.Fake4K, "fake-4k"}, {verdict.NoHDR, "no-hdr"}, {verdict.LowBitrate, "low-bitrate"}} {
		if x.on {
			v.Verdict = append(v.Verdict, x.name)
		}
	}
	var name string
	name, v.sound = audioName(tc.AudioCodec, tc.AudioProfile)
	v.lossless = losslessAudio(tc.AudioCodec, tc.AudioProfile)
	v.channels = tc.Channels
	v.Audio = strings.TrimSpace(name + " " + channelsName(tc.Channels))
	v.Label = v.baseLabel()
	return v
}

// baseLabel: resolution, HDR and tags (VOSTFR…). Audio and bitrate are only added to tell apart two versions
// that would otherwise have the same label (see distinguish).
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

// closeBitrate: two bitrates equal within 5% (or one unknown).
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

// rate is the one bitrate of a version, for ranking and labels: the measured one when known, the provider's
// declared one otherwise. Comparing a single value per version keeps the ranking transitive.
func (v sourceView) rate() int {
	if v.MeasuredBitrate > 0 {
		return v.MeasuredBitrate
	}
	return v.Bitrate
}

// same: the same file published twice (genre category…): same picture, same audio, same bitrate within 5%.
func same(a, b sourceView) bool {
	return a.baseLabel() == b.baseLabel() && a.Container == b.Container && a.Audio == b.Audio && closeBitrate(a.rate(), b.rate())
}

// better tells whether a is more faithful than b: resolution, then HDR, then lossless audio, then bitrate (gap over
// 5%), then audio. A version whose duration does not match the movie goes after the others.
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
	// Lossless audio before bitrate: a remux with TrueHD or DTS-HD MA beat by a slightly heavier
	// encode with lossy audio lost the studio sound for a gain the picture rarely shows.
	if a.lossless != b.lossless {
		return a.lossless
	}
	if !closeBitrate(a.rate(), b.rate()) {
		return a.rate() > b.rate()
	}
	if a.sound != b.sound {
		return a.sound > b.sound
	}
	return a.channels > b.channels
}

// sourceViews groups identical sources (often the same file published in several categories), ranks them from
// the most faithful to the least faithful and marks the version played by default: the most faithful one the
// device can play (see deviceCaps). runtime is the movie's TMDb duration in seconds (0 if unknown): the
// provider sometimes publishes another movie or a cut version under the same name, recognizable by its duration.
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
				// Same file: keep the best described source (checked sheet first, then known bitrate).
				if (v.checked && !out[i].checked) || (v.checked == out[i].checked && out[i].rate() == 0 && v.rate() > 0) {
					out[i] = v
				}
				continue next
			}
		}
		out = append(out, v)
	}
	// Sources without any quality hint: most often the HD file already listed, republished in a genre category.
	// They are not offered when an identified HD/SD version exists.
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

// durationLabel: "1 h 30", "52 min".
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

// distinguish completes identical labels with the audio when it differs, then with the bitrate, so the choice
// shows what sets the versions apart.
func distinguish(views []sourceView) {
	sounds := map[string]map[string]bool{} // label → different audio formats among the versions carrying it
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
		if n[views[i].Label] > 1 && views[i].rate() > 0 {
			views[i].Label += " · " + strings.Replace(strconv.FormatFloat(float64(views[i].rate())/1000, 'f', 1, 64), ".", ",", 1) + " Mb/s"
		}
	}
}

// deviceCaps: what the device can play. Without hints, a browser: 1080p at most, without Dolby Vision (wrong
// colors outside compatible devices). Kinoria's native players play everything (?best=1), except Dolby Vision when
// their screen lacks it (?best=1&dv=0); a browser announces the rest through ?caps=4k,dv.
type deviceCaps struct {
	all, uhd, dv bool
	noHEVC       bool // the browser cannot play HEVC (?hevc=0): an H.264 version avoids transcoding
	noDV         bool // native player on a screen without Dolby Vision: profile 5 (no HDR10 base) is avoided
}

func capsOf(r *http.Request) deviceCaps {
	q := r.URL.Query()
	if q.Get("best") == "1" {
		return deviceCaps{all: true, noDV: q.Get("dv") == "0"}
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

// allows tells whether the device plays this version. A screen without Dolby Vision shows profile 8 through
// its HDR10 / HLG base layer, but profile 5 has none (green and purple picture), and Android players do not fall back to
// the one of profile 7 (sound on a black picture): a Dolby Vision version whose profile is not known to be 8 is avoided there whenever another version exists.
func (c deviceCaps) allows(v sourceView) bool {
	if c.all {
		return !c.noDV || v.HDR != "Dolby Vision" || v.dvProfile == 8 || v.dvProfile == 0 && v.pqBase
	}
	return (v.Resolution != "4K" || c.uhd) && (v.HDR != "Dolby Vision" || c.dv)
}

// pick returns the index of the default version among already ranked versions: the first one the device plays,
// failing that the most faithful (versions with a suspicious duration, ranked last, are only taken as a last resort).
// A browser without HEVC first takes an H.264 version it plays as is, rather than a transcode.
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

// pickSource returns the requested source (?source=<relation id>) or the default one.
// ok is false if the sources are unknown.
func (s *Server) pickSource(r *http.Request, t *store.Title, src source.Source) (movieSource, bool) {
	srcs, err := s.loadSources(r.Context(), t, src)
	srcs = s.viewer(r).filterSources(srcs) // restricted account: versions of denied categories removed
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

// movieTarget designates the movie to play, with the chosen source when it is known.
func movieTarget(src source.Source, t *store.Title, ver movieSource, ok bool) source.Ref {
	// Each version is a stream in its own right (stream_id + extension).
	return source.Ref{Kind: "movie", ID: ver.StreamID, Container: ver.Container}
}

// versioned: a movie or series whose version can be chosen, with a configured source.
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

// sources: GET /api/titles/{id}/sources — available versions of a movie or series.
func (s *Server) sources(w http.ResponseWriter, r *http.Request) {
	t, src, ok := s.versioned(w, r)
	if !ok {
		return
	}
	srcs, err := s.loadSources(r.Context(), t, src)
	srcs = s.viewer(r).filterSources(srcs) // restricted account: versions of denied categories removed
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

// streamSources: versions of a movie grouped by Kinoria, read from the streams table.
// Technical details (provider call) are only requested if there is a choice to make, then kept.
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
			// Series: the details of an already cached episode describe the publication (no provider call).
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

// versionRules returns the version tag rules set in the administration.
func (s *Server) versionRules() []catalog.Rule {
	rules, _ := catalog.ParseRules(s.app.Settings().VersionRules) // already validated when saved
	return rules
}
