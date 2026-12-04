package api

import (
	"fmt"
	"net/http"
	"strconv"

	"kinoria/internal/play"
)

// subsParam reads ?sid= (subtitle session chosen by the player) for a conversion; the session is tied to the
// account and to the movie or episode, the only ones allowed to read its cues.
func subsParam(r *http.Request, title, episode int64) play.Subs {
	sid := r.URL.Query().Get("sid")
	if !play.ValidSID(sid) {
		return play.Subs{}
	}
	return play.Subs{SID: sid, Owner: subsOwner(r, title, episode)}
}

func subsOwner(r *http.Request, title, episode int64) string {
	return fmt.Sprintf("%d:%d:%d", currentUser(r).ID, title, episode)
}

// subtitles: GET /api/titles/{id}/subtitles and /api/titles/{id}/episodes/{eid}/subtitles?sid=&track=&from=
// Cues of track `track` extracted during the ongoing conversion (no provider call), starting from the
// from-th one. done: the conversion is over, nothing more will come for this session.
// seekStart: GET /api/seek-start?token= — real start (seconds) of the conversion opened with ?seek=token after a
// seek: the keyframe it began on, before the position asked for (ticket #157). 404 until ffmpeg has muxed its first
// packets.
func (s *Server) seekStart(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if !play.ValidSeekToken(token) {
		http.Error(w, "paramètres invalides", http.StatusBadRequest)
		return
	}
	start, ok := s.play.SeekStart(token)
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, map[string]float64{"start": start})
}

func (s *Server) subtitles(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	var eid int64
	if r.PathValue("eid") != "" {
		if eid, ok = pathID(r, "eid"); !ok {
			http.NotFound(w, r)
			return
		}
	}
	q := r.URL.Query()
	track, err1 := strconv.Atoi(q.Get("track"))
	from, _ := strconv.Atoi(q.Get("from"))
	if err1 != nil || !play.ValidSID(q.Get("sid")) {
		http.Error(w, "paramètres invalides", http.StatusBadRequest)
		return
	}
	cues, ended, ok := s.play.Cues(q.Get("sid"), subsOwner(r, id, eid), track, from)
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, map[string]any{"cues": cues, "next": from + len(cues), "done": ended})
}
