package tmdb

import (
	"encoding/json"
	"testing"
)

func TestPickers(t *testing.T) {
	var d details
	err := json.Unmarshal([]byte(`{
		"images": {"logos": [
			{"file_path": "/de.png", "iso_639_1": "de"},
			{"file_path": "/null.png", "iso_639_1": null},
			{"file_path": "/en.png", "iso_639_1": "en"}
		]},
		"videos": {"results": [
			{"key": "clip", "site": "YouTube", "type": "Clip", "iso_639_1": "fr", "official": true},
			{"key": "en-trailer", "site": "YouTube", "type": "Trailer", "iso_639_1": "en", "official": true},
			{"key": "fr-teaser", "site": "YouTube", "type": "Teaser", "iso_639_1": "fr", "official": true},
			{"key": "vimeo", "site": "Vimeo", "type": "Trailer", "iso_639_1": "fr", "official": true}
		]},
		"credits": {"cast": [{"name": "A"}, {"name": "B"}], "crew": [{"name": "D", "job": "Director"}, {"name": "P", "job": "Producer"}]},
		"created_by": [{"name": "C"}],
		"original_language": "ja"
	}`), &d)
	if err != nil {
		t.Fatal(err)
	}
	if d.OriginalLang != "ja" {
		t.Errorf("original language = %q", d.OriginalLang)
	}
	if got := d.pickLogo(); got != "/en.png" {
		t.Errorf("logo = %q", got)
	}
	if got := d.pickTrailer(); got != "fr-teaser" {
		t.Errorf("trailer = %q", got)
	}
	cast, dirs := d.people()
	if len(cast) != 2 || len(dirs) != 2 || dirs[0].Name != "D" || dirs[1].Name != "C" {
		t.Errorf("people = %v %v", cast, dirs)
	}
}
