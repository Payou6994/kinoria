package dispatcharr

import (
	"encoding/json"
	"testing"
)

func TestParseEpisodes(t *testing.T) {
	var m map[string]any
	if err := json.Unmarshal([]byte(`{"episodes":{
		"2":[{"id":21,"uuid":"u21","season_number":2,"episode_number":1,"title":"Retour","duration_secs":2700,"container_extension":"MKV","movie_image":"http://i/21.jpg"}],
		"1":[{"id":12,"uuid":"u12","episode_number":2,"name":"Deux","plot":"…","container_extension":""},
		     {"id":11,"uuid":"u11","season_number":1,"episode_number":1,"name":"Pilote","duration_secs":"3000"},
		     {"id":13,"uuid":"","episode_number":3}]
	}}`), &m); err != nil {
		t.Fatal(err)
	}
	eps := parseEpisodes(m)
	if len(eps) != 3 {
		t.Fatalf("3 épisodes attendus (sans uuid ignoré) : %+v", eps)
	}
	if eps[0].ID != 11 || eps[1].ID != 12 || eps[2].ID != 21 {
		t.Fatalf("ordre saison/numéro : %+v", eps)
	}
	if eps[1].Season != 1 || eps[1].Container != "mp4" || eps[0].Duration != 3000 || eps[2].Container != "mkv" || eps[2].Name != "Retour" {
		t.Fatalf("champs : %+v", eps)
	}
}

func TestStreamAgentDependsOnSource(t *testing.T) {
	if a, b := streamAgent("http://d/proxy/vod/movie/x?stream_id=1"), streamAgent("http://d/proxy/vod/movie/x/vod_1?stream_id=2"); a == b {
		t.Fatalf("même User-Agent pour deux sources : %q", a)
	}
	if streamAgent("http://d/proxy/vod/movie/x") != "Bingarr" {
		t.Fatal("User-Agent par défaut")
	}
}
