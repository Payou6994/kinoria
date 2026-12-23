package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"kinoria/internal/play"
	"kinoria/internal/source"
	"kinoria/internal/store"
)

func measuresServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := &Server{st: st}
	s.episodeLists.Store("ep-1", episodeList{titleID: 7})
	return s, st
}

// A batch for a known episode is saved under its title; one for an unknown episode is dropped.
func TestMeasuresHeardSaves(t *testing.T) {
	s, st := measuresServer(t)
	s.measuresHeard(source.Ref{Kind: "episode", ID: "ep-1"}, "mkv", 120, make([]byte, 10*play.MeasureSize))
	s.measuresHeard(source.Ref{Kind: "episode", ID: "ep-x"}, "mkv", 0, make([]byte, play.MeasureSize))

	_, have, err := st.Measures(context.Background(), "ep-1", play.MeasureSchema, play.MeasureSize)
	if err != nil {
		t.Fatal(err)
	}
	if len(have) != 130 {
		t.Fatalf("measured up to second %d, want 130", len(have))
	}
	for second, measured := range have {
		if measured != (second >= 120) {
			t.Fatalf("second %d measured: %v", second, measured)
		}
	}
	if _, have, err = st.Measures(context.Background(), "ep-x", play.MeasureSchema, play.MeasureSize); err != nil || len(have) != 0 {
		t.Fatalf("unknown episode saved: %d seconds, %v", len(have), err)
	}
}

// GET /api/admin/credits carries the census.
func TestCreditsAdminCensus(t *testing.T) {
	s, _ := measuresServer(t)
	census := func() map[string]json.RawMessage {
		t.Helper()
		w := httptest.NewRecorder()
		s.creditsAdmin(w, httptest.NewRequest("GET", "/api/admin/credits", nil))
		var out struct {
			Census map[string]json.RawMessage `json:"census"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%v: %s", err, w.Body)
		}
		return out.Census
	}
	check := func(got map[string]json.RawMessage, want map[string]string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("census: %s", got)
		}
		for k, v := range want {
			if string(got[k]) != v {
				t.Fatalf("census.%s = %s, want %s", k, got[k], v)
			}
		}
	}
	// Nothing known yet: empty maps, never null.
	check(census(), map[string]string{"markers": "{}", "seasonsLearned": "0", "seasonsChaptered": "0", "heard": "{}", "heardSeconds": "0"})

	s.measuresHeard(source.Ref{Kind: "episode", ID: "ep-1"}, "mkv", 120, make([]byte, 10*play.MeasureSize))
	check(census(), map[string]string{"markers": "{}", "seasonsLearned": "0", "seasonsChaptered": "0", "heard": `{"mkv":1}`, "heardSeconds": "10"})
}
