package tmdb

import (
	"encoding/json"
	"testing"
)

func TestCertAge(t *testing.T) {
	var rd releaseDates
	_ = json.Unmarshal([]byte(`{"results":[
		{"iso_3166_1":"US","release_dates":[{"certification":"R"}]},
		{"iso_3166_1":"FR","release_dates":[{"certification":""},{"certification":"12"}]}]}`), &rd)
	if got := rd.age(); got != 12 {
		t.Errorf("France d'abord : %d", got)
	}
	_ = json.Unmarshal([]byte(`{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"PG-13"}]}]}`), &rd)
	if got := rd.age(); got != 13 {
		t.Errorf("États-Unis à défaut : %d", got)
	}
	var cr contentRatings
	_ = json.Unmarshal([]byte(`{"results":[{"iso_3166_1":"FR","rating":"TP"},{"iso_3166_1":"US","rating":"TV-MA"}]}`), &cr)
	if got := cr.age(); got != 0 {
		t.Errorf("série tous publics : %d", got)
	}
	_ = json.Unmarshal([]byte(`{"results":[{"iso_3166_1":"DE","rating":"16"}]}`), &cr)
	if got := cr.age(); got != -1 {
		t.Errorf("ni France ni États-Unis : %d", got)
	}
}
