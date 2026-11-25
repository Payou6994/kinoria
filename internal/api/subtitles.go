package api

import (
	"fmt"
	"net/http"
	"strconv"

	"kinoria/internal/play"
)

// subsParam lit ?sid= (session de sous-titres choisie par le lecteur) pour une conversion ; la session est liée au
// compte et au film ou à l'épisode, seuls autorisés à en lire les répliques.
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

// subtitles : GET /api/titles/{id}/subtitles et /api/titles/{id}/episodes/{eid}/subtitles?sid=&track=&from=
// Répliques de la piste track extraites pendant la conversion en cours (aucun appel au fournisseur), à partir de la
// from-ième. done : la conversion est finie, plus rien n'arrivera pour cette session.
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
