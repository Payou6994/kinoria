package api

import (
	"net/http"
	"strconv"

	"kinoria/internal/patterns"
	"kinoria/internal/play"
	"kinoria/internal/source"
)

// Test patterns (#288): files bundled with Kinoria, read like a movie but without any provider: no connection lease,
// no viewing activity, no progress, no credits events, no correction of a catalogue sheet.

// patternView is a pattern as the settings list it.
type patternView struct {
	patterns.Pattern
	Resolution string `json:"resolution"`
}

// patternList: GET /api/patterns — the bundled test patterns, in display order.
func (s *Server) patternList(w http.ResponseWriter, r *http.Request) {
	all := patterns.All()
	out := make([]patternView, len(all))
	for i, p := range all {
		out[i] = patternView{p, resolution(p.Width, p.Height)}
	}
	writeJSON(w, out)
}

// patternOf finds the pattern of the request; 404 otherwise.
func patternOf(w http.ResponseWriter, r *http.Request) (patterns.Pattern, bool) {
	p, ok := patterns.Get(r.PathValue("id"))
	if !ok {
		http.Error(w, "mire introuvable", http.StatusNotFound)
	}
	return p, ok
}

// patternPlan picks the playback mode like plan does for a movie: direct for an MP4, remux for an MKV, direct when
// the native player asks for the original file (?direct=1), conversion when the browser cannot decode HEVC (?hevc=0)
// or play Dolby audio (?ac3=0).
func (s *Server) patternPlan(r *http.Request, p patterns.Pattern) (play.Info, source.Tech, source.Ref, error) {
	tc := patterns.Tech(p)
	target := source.Ref{Kind: "pattern", ID: p.ID, Container: p.Container}
	if r.URL.Query().Get("direct") == "1" {
		return play.Info{Mode: play.Direct, Container: p.Container}, tc, target, nil
	}
	info := play.Info{Mode: play.Remux, Container: p.Container}
	if play.DirectContainer(p.Container) {
		info.Mode = play.Direct
	}
	if info.Mode == play.Direct && r.URL.Query().Get("ac3") == "0" && tc.AudioCodec != "" && !browserAudio[tc.AudioCodec] {
		info.Mode = play.Remux
	}
	transcode, err := s.videoPlan(r, tc.VideoCodec)
	if err != nil {
		return info, tc, target, err
	}
	if transcode {
		info.Mode = play.Transcode
	}
	return info, tc, target, nil
}

// patternPlay: GET /api/patterns/{id}/play — same shape as a movie's playback information.
func (s *Server) patternPlay(w http.ResponseWriter, r *http.Request) {
	p, ok := patternOf(w, r)
	if !ok {
		return
	}
	info, tc, target, err := s.patternPlan(r, p)
	if err != nil {
		playError(w, err)
		return
	}
	writeJSON(w, map[string]any{"mode": info.Mode, "container": info.Container, "duration": p.Duration,
		"title": map[string]any{"id": 0, "name": p.Title}, "tonemapOff": false,
		"tracks": s.tracksOf(target), "resolution": resolution(tc.Width, tc.Height), "hdr": tc.HDR, "frameRate": fps(tc.FrameRate)})
}

// patternTracks: GET /api/patterns/{id}/tracks — same shape as a movie's tracks (the player polls it during a conversion).
func (s *Server) patternTracks(w http.ResponseWriter, r *http.Request) {
	p, ok := patternOf(w, r)
	if !ok {
		return
	}
	target := source.Ref{Kind: "pattern", ID: p.ID, Container: p.Container}
	if d := s.play.Duration(target); d > 0 {
		w.Header().Set("X-Duration", strconv.Itoa(d))
	}
	writeJSON(w, s.tracksOf(target))
}

// patternSlots caps the pattern conversions (remux, transcode) running at once, so that no profile can start
// many ffmpeg processes on the server. Direct plays are not limited.
var patternSlots = make(chan struct{}, 2)

const patternsBusy = "Trop de mires en cours de lecture, réessayez dans un instant."

// takePatternSlot reserves a conversion slot without waiting; the caller frees it with <-patternSlots.
func takePatternSlot() bool {
	select {
	case patternSlots <- struct{}{}:
		return true
	default:
		return false
	}
}

// patternStream: GET /api/patterns/{id}/stream — direct, remux or conversion of the embedded file.
func (s *Server) patternStream(w http.ResponseWriter, r *http.Request) {
	w = &sentWriter{ResponseWriter: w, admin: isAdmin(r)}
	p, ok := patternOf(w, r)
	if !ok {
		return
	}
	info, tc, target, err := s.patternPlan(r, p)
	if err != nil {
		playError(w, err)
		return
	}
	src := patterns.Source{}
	start, _ := strconv.ParseFloat(r.URL.Query().Get("start"), 64)
	start = max(start, 0)
	switch info.Mode {
	case play.Direct:
		err = play.ServeDirect(w, r, src, target)
	case play.Transcode:
		if !takePatternSlot() {
			http.Error(w, patternsBusy, http.StatusServiceUnavailable)
			return
		}
		defer func() { <-patternSlots }()
		audio := s.audioParam(r, target)
		out := s.appleAudio(r, target, audio, tc)
		w.Header().Set("Kinoria-Audio", out.String())
		err = s.play.ServeTranscode(w, r, src, target, s.hardware().Device, start,
			play.TranscodeOpts{Width: tc.Width, Height: tc.Height, HDR: tc.HDR != "", Audio: audio, AudioOut: out, FPS: fps(tc.FrameRate)}, play.Subs{})
	default:
		if !takePatternSlot() {
			http.Error(w, patternsBusy, http.StatusServiceUnavailable)
			return
		}
		defer func() { <-patternSlots }()
		audio := s.audioParam(r, target)
		out := s.appleAudio(r, target, audio, tc)
		w.Header().Set("Kinoria-Audio", out.String())
		err = s.play.ServeRemux(w, r, src, target, start, audio, out, play.Subs{})
	}
	if err != nil {
		playError(w, err)
	}
}
