package api

import (
	"testing"

	"kinoria/internal/app"
	"kinoria/internal/catalog"
	"kinoria/internal/source"
)

func TestSourceViews(t *testing.T) {
	srcs := []movieSource{
		{Version: source.Version{ID: 1, Category: "|FR| 4K DOLBY VISION ", Container: "mkv"},
			Tech: source.Tech{VideoCodec: "png", Width: 1280, Height: 720, Bitrate: 15207}, HasTech: true},
		{Version: source.Version{ID: 2, Category: "|FR| SCIENCE-FICTION", Container: "mkv"}},
		{Version: source.Version{ID: 3, Category: "|FR| THRILLER", Container: "mkv"}},
		{Version: source.Version{ID: 4, Category: "|FR| DRAME", Container: "mkv"},
			Tech: source.Tech{VideoCodec: "h264", Width: 1920, Height: 800, Bitrate: 3108}, HasTech: true},
	}
	rules, err := catalog.ParseRules(app.DefaultVersionRules)
	if err != nil {
		t.Fatal(err)
	}
	v := sourceViews(srcs, rules, false)
	if len(v) != 2 {
		t.Fatalf("2 versions attendues (sources sans indication masquées) : %+v", v)
	}
	if v[0].ID != 1 || v[0].Label != "4K · Dolby Vision" || v[0].Default {
		t.Errorf("4K : %+v", v[0])
	}
	if v[1].ID != 4 || v[1].Label != "HD 1080p" || !v[1].Default {
		t.Errorf("HD par défaut : %+v", v[1])
	}

	// Seulement des sources sans indication : une seule version proposée, regroupée.
	only := sourceViews(srcs[1:3], rules, false)
	if len(only) != 1 || only[0].Label != "Version standard" || !only[0].Default {
		t.Errorf("sources inconnues : %+v", only)
	}

	vost := describe(movieSource{Version: source.Version{ID: 9, Category: "VOSTFR 1080P"}}, rules)
	if vost.Label != "HD 1080p · VOSTFR" {
		t.Errorf("VOSTFR : %+v", vost)
	}
}

// Lecteur natif (best) : la version par défaut est la meilleure, Dolby Vision compris.
func TestSourceViewsBest(t *testing.T) {
	srcs := []movieSource{
		{Version: source.Version{ID: 1, Category: "FILMS 4K DOLBY VISION"}},
		{Version: source.Version{ID: 2, Category: "FILMS 1080P"}},
	}
	v := sourceViews(srcs, nil, true)
	if len(v) != 2 || v[0].ID != 1 || !v[0].Default || v[1].Default {
		t.Fatalf("best : %+v", v)
	}
	if v := sourceViews(srcs, nil, false); v[0].Default || !v[1].Default {
		t.Fatalf("navigateur : %+v", v)
	}
}
