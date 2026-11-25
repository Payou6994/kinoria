package api

import (
	"testing"

	"bingarr/internal/dispatcharr"
)

func TestSourceViews(t *testing.T) {
	srcs := []movieSource{
		{Provider: dispatcharr.Provider{RelationID: 1, Category: "|FR| 4K DOLBY VISION ", Extension: "mkv"},
			Tech: dispatcharr.Tech{VideoCodec: "png", Width: 1280, Height: 720, Bitrate: 15207}, HasTech: true},
		{Provider: dispatcharr.Provider{RelationID: 2, Category: "|FR| SCIENCE-FICTION", Extension: "mkv"}},
		{Provider: dispatcharr.Provider{RelationID: 3, Category: "|FR| THRILLER", Extension: "mkv"}},
		{Provider: dispatcharr.Provider{RelationID: 4, Category: "|FR| DRAME", Extension: "mkv"},
			Tech: dispatcharr.Tech{VideoCodec: "h264", Width: 1920, Height: 800, Bitrate: 3108}, HasTech: true},
	}
	v := sourceViews(srcs)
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
	only := sourceViews(srcs[1:3])
	if len(only) != 1 || only[0].Label != "Version standard" || !only[0].Default {
		t.Errorf("sources inconnues : %+v", only)
	}

	vost := describe(movieSource{Provider: dispatcharr.Provider{RelationID: 9, Category: "VOSTFR 1080P"}})
	if vost.Label != "HD 1080p · VOSTFR" {
		t.Errorf("VOSTFR : %+v", vost)
	}
}
