package api

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"kinoria/internal/store"
)

// Administration of the credits learned ahead (ticket #269): its bounds, what it does, and "learn now".

type creditsStatus struct {
	Settings creditsSettings       `json:"settings"`
	Current  string                `json:"current,omitempty"` // series being learned
	Since    *time.Time            `json:"since,omitempty"`
	Used     int64                 `json:"used"`    // bytes downloaded today
	Allowed  bool                  `json:"allowed"` // the settings let it run now
	Queued   []creditsQueued       `json:"queued"`  // series to learn first
	Learned  []store.LearnedSeason `json:"learned"`
	Census   creditsCensus         `json:"census"`
}

type creditsQueued struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// creditsAdmin: GET /api/admin/credits.
func (s *Server) creditsAdmin(w http.ResponseWriter, r *http.Request) {
	set := s.creditsSettings(r.Context())
	st := creditsStatus{Settings: set, Used: s.learning.usedToday(), Allowed: set.allows(time.Now()), Queued: []creditsQueued{}}
	s.learning.mu.Lock()
	st.Current = s.learning.current
	if st.Current != "" {
		since := s.learning.since
		st.Since = &since
	}
	queue := append([]int64(nil), s.learning.queue...)
	s.learning.mu.Unlock()
	for _, id := range queue {
		if t, err := s.st.Get(r.Context(), id); err == nil && t != nil {
			st.Queued = append(st.Queued, creditsQueued{ID: id, Name: t.Name})
		}
	}
	learned, err := s.st.LearnedSeasons(r.Context(), 100)
	if err != nil {
		http.Error(w, "erreur interne", http.StatusInternalServerError)
		return
	}
	st.Learned = learned
	if st.Learned == nil {
		st.Learned = []store.LearnedSeason{}
	}
	st.Census = s.census(r.Context())
	writeJSON(w, st)
}

// creditsSaveSettings: PUT /api/admin/credits/settings.
func (s *Server) creditsSaveSettings(w http.ResponseWriter, r *http.Request) {
	var in creditsSettings
	if !readJSON(w, r, &in) {
		return
	}
	if in.From < 0 || in.From > 24 || in.To < 0 || in.To > 24 || in.BudgetGB < 0 || in.BudgetGB > 1000 {
		http.Error(w, "réglages invalides", http.StatusBadRequest)
		return
	}
	enabled := "1"
	if !in.Enabled {
		enabled = "0"
	}
	if err := s.st.SaveSettings(r.Context(), map[string]string{
		kCreditsEnabled: enabled,
		kCreditsHours:   fmt.Sprintf("%d-%d", in.From, in.To),
		kCreditsBudget:  strconv.Itoa(in.BudgetGB),
	}); err != nil {
		http.Error(w, "erreur interne", http.StatusInternalServerError)
		return
	}
	set := s.creditsSettings(r.Context())
	if !set.allows(time.Now()) {
		s.learning.yield() // turned off, or outside its hours: the learning in progress stops
	}
	s.learning.nudge()
	writeJSON(w, set)
}

// creditsLearnNow: POST /api/admin/credits/{id} — learn this series first.
func (s *Server) creditsLearnNow(w http.ResponseWriter, r *http.Request) {
	t, ok := s.creditsSeries(w, r)
	if !ok {
		return
	}
	s.learning.enqueue(t.ID)
	w.WriteHeader(http.StatusNoContent)
}

// creditsForget: DELETE /api/admin/credits/{id} — forget what was learned of a series: it is learned again later.
func (s *Server) creditsForget(w http.ResponseWriter, r *http.Request) {
	t, ok := s.creditsSeries(w, r)
	if !ok {
		return
	}
	if err := s.st.ForgetCredits(r.Context(), t.ID); err != nil {
		http.Error(w, "erreur interne", http.StatusInternalServerError)
		return
	}
	s.learning.forget(t.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) creditsSeries(w http.ResponseWriter, r *http.Request) (*store.Title, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil, false
	}
	t, err := s.st.Get(r.Context(), id)
	if err != nil || t == nil || t.Kind != "series" {
		http.NotFound(w, r)
		return nil, false
	}
	return t, true
}

// learningID: the learning's line in the dashboard's activity (it holds the provider connection).
const learningID = "credits-learning"

// learningActivity returns the learning in progress as an activity line, if any.
func (s *Server) learningActivity(r *http.Request) (playing, bool) {
	s.learning.mu.Lock()
	defer s.learning.mu.Unlock()
	if s.learning.what == "" {
		return playing{}, false
	}
	return playing{ID: learningID, User: "Kinoria", Device: tr(r, "Serveur"), Since: s.learning.since,
		What: tr(r, s.learning.what)}, true
}
