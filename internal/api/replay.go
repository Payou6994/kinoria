package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"kinoria/internal/play"
	"kinoria/internal/source"
	"kinoria/internal/store"
)

// Live TV replay (ticket #228): a programme of a channel whose provider keeps the archive (tv_archive), from its
// start or from a minute of it, through one provider connection and only on a user's request. Played like the
// channel: as is for the native players (direct=1), converted for browsers.

// replayWindow: how far back a programme may be asked for (providers keep a few days at most).
const replayWindow = 7 * 24 * time.Hour

// replayStream: GET /api/live/{id}/replay?start=<unix>[&from=<unix>] — the programme starting at start, played from
// from (a minute within it, start by default).
func (s *Server) replayStream(w http.ResponseWriter, r *http.Request) {
	w = &sentWriter{ResponseWriter: w, admin: isAdmin(r)}
	id, ok := pathID(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	c, found, err := s.st.Channel(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	if !found || !s.viewer(r).allowsChannel(c) {
		http.NotFound(w, r)
		return
	}
	if !c.Archive {
		http.Error(w, "cette chaîne n'a pas d'archive chez le fournisseur", http.StatusNotFound)
		return
	}
	q := r.URL.Query()
	startUnix, err := strconv.ParseInt(q.Get("start"), 10, 64)
	now := time.Now()
	if err != nil || startUnix <= 0 || time.Unix(startUnix, 0).After(now) || now.Sub(time.Unix(startUnix, 0)) > replayWindow {
		http.Error(w, "émission hors de l'archive", http.StatusBadRequest)
		return
	}
	prog, ok := s.programmeAt(r, c, time.Unix(startUnix, 0))
	if !ok {
		http.Error(w, "émission introuvable dans le guide", http.StatusNotFound)
		return
	}
	from := prog.Start
	if f, err := strconv.ParseInt(q.Get("from"), 10, 64); err == nil && f > prog.Start.Unix() && f < prog.Stop.Unix() {
		from = time.Unix(f, 0)
	}
	from = from.Truncate(time.Minute) // the archive is cut by the minute
	minutes := int(prog.Stop.Sub(from).Minutes()) + 1
	src := s.app.Source()
	if src == nil {
		http.Error(w, "aucune source n'est configurée", http.StatusServiceUnavailable)
		return
	}
	label := fmt.Sprintf("« %s » en replay sur %s", prog.Title, c.Name)
	r, done, ok := s.track(w, r, fmt.Sprintf("%d:replay:%d:%d", userID(r), c.Key, prog.Start.Unix()), label,
		store.HistoryEntry{Kind: "live", TitleID: c.Key, Name: c.Name, Detail: prog.Title})
	if !ok {
		return
	}
	defer done()
	key := fmt.Sprintf("replay:%d:%d", c.Key, from.Unix())
	stream := src.Stream(source.Ref{Kind: "timeshift", ID: strconv.FormatInt(c.Key, 10), Start: from, Minutes: minutes})
	open := func() (io.ReadCloser, func(), error) {
		release, err := s.channelLease(r, "0:"+key, c.Key, label)
		if err != nil {
			return nil, nil, err
		}
		resp, err := stream.Open(r.Context(), "")
		if err != nil {
			release()
			return nil, nil, err
		}
		return resp.Body, release, nil
	}
	if q.Get("direct") == "1" {
		err = s.play.ServeLiveDirect(w, r, key, open)
	} else {
		hw := s.hardware()
		err = s.play.ServeLive(w, r, key, open, play.LiveOpts{GPU: hw.Available, Device: hw.Device, NoHEVC: q.Get("hevc") == "0"})
	}
	var refused errLiveRefused
	switch {
	case errors.As(err, &refused):
		http.Error(w, refused.msg, http.StatusConflict)
	case err != nil:
		playError(w, err)
	}
}

// programmeAt finds the programme of a channel starting at start (or airing then) in the stored guide.
func (s *Server) programmeAt(r *http.Request, c store.Channel, start time.Time) (store.Programme, bool) {
	key := store.GuideKey(c)
	progs, err := s.st.Schedule(r.Context(), []string{key}, start, start.Add(time.Minute))
	if err != nil {
		return store.Programme{}, false
	}
	for _, p := range progs[key] {
		if !p.Start.After(start) && p.Stop.After(start) {
			return p, true
		}
	}
	return store.Programme{}, false
}
