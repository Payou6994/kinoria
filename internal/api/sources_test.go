package api

import (
	"fmt"
	"net/http/httptest"
	"strings"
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
	v := sourceViews(srcs, rules, deviceCaps{}, 0)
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
	only := sourceViews(srcs[1:3], rules, deviceCaps{}, 0)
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
	v := sourceViews(srcs, nil, deviceCaps{all: true}, 0)
	if len(v) != 2 || v[0].ID != 1 || !v[0].Default || v[1].Default {
		t.Fatalf("best : %+v", v)
	}
	if v := sourceViews(srcs, nil, deviceCaps{}, 0); v[0].Default || !v[1].Default {
		t.Fatalf("navigateur : %+v", v)
	}
}

// Classement : définition, puis HDR, puis débit, puis son ; versions identiques regroupées, les autres distinguées.
func TestSourceViewsRanking(t *testing.T) {
	tech := func(hdr string, kbps int, codec, profile string, ch int) source.Tech {
		return source.Tech{VideoCodec: "hevc", Width: 3840, Height: 2160, HDR: hdr, Bitrate: kbps, AudioCodec: codec, AudioProfile: profile, Channels: ch}
	}
	srcs := []movieSource{
		{Version: source.Version{ID: 1, Container: "mkv"}, Tech: tech("", 60000, "truehd", "", 8)},
		{Version: source.Version{ID: 2, Container: "mkv"}, Tech: tech("HDR10", 15000, "eac3", "", 6)},
		{Version: source.Version{ID: 3, Container: "mkv"}, Tech: tech("HDR10", 60000, "aac", "", 2)},
		{Version: source.Version{ID: 4, Container: "mkv"}, Tech: tech("HDR10", 61000, "truehd", "Dolby TrueHD + Dolby Atmos", 8)},
		{Version: source.Version{ID: 5, Container: "mkv"}, Tech: tech("HDR10", 61500, "truehd", "Dolby TrueHD + Dolby Atmos", 8)}, // même fichier que 4
		{Version: source.Version{ID: 6, Container: "mkv"}, Tech: tech("Dolby Vision", 20000, "eac3", "", 6)},
	}
	v := sourceViews(srcs, nil, deviceCaps{all: true}, 0)
	var ids []int64
	for _, x := range v {
		ids = append(ids, x.ID)
	}
	want := []int64{6, 4, 3, 2, 1}
	if fmt.Sprint(ids) != fmt.Sprint(want) {
		t.Fatalf("ordre %v, attendu %v", ids, want)
	}
	if !v[0].Default {
		t.Errorf("Dolby Vision par défaut pour le lecteur natif : %+v", v[0])
	}
	if v[1].Label != "4K · HDR10 · Dolby TrueHD Atmos 7.1" || v[2].Label != "4K · HDR10 · AAC stéréo" {
		t.Errorf("libellés : %q, %q", v[1].Label, v[2].Label)
	}
	if v[0].Label != "4K · Dolby Vision" || v[4].Label != "4K" {
		t.Errorf("libellés uniques sans son : %q, %q", v[0].Label, v[4].Label)
	}
	// Navigateur 4K sans Dolby Vision : la meilleure 4K HDR10.
	if v := sourceViews(srcs, nil, deviceCaps{uhd: true}, 0); !v[1].Default {
		t.Errorf("caps 4k : %+v", v)
	}
}

func TestCapsOf(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/titles/1/sources?caps=4k,dv", nil)
	if c := capsOf(r); !c.uhd || !c.dv || c.all {
		t.Errorf("caps : %+v", c)
	}
	r = httptest.NewRequest("GET", "/api/titles/1/sources?best=1", nil)
	if c := capsOf(r); !c.all {
		t.Errorf("best : %+v", c)
	}
}

// Même image, même son, débits différents : le libellé montre le débit, pas le son qui ne les distingue pas.
func TestSourceViewsBitrateLabel(t *testing.T) {
	hd := func(id int64, kbps int) movieSource {
		return movieSource{Version: source.Version{ID: id, Container: "mkv"},
			Tech: source.Tech{VideoCodec: "h264", Width: 1920, Height: 1080, Bitrate: kbps, AudioCodec: "ac3", Channels: 6}}
	}
	v := sourceViews([]movieSource{hd(1, 4209), hd(2, 5989), hd(3, 4300)}, nil, deviceCaps{}, 0)
	if len(v) != 2 || v[0].Label != "HD 1080p · 6,0 Mb/s" || v[1].Label != "HD 1080p · 4,2 Mb/s" || !v[0].Default {
		t.Fatalf("versions : %+v", v)
	}
}

// Version de durée très différente du film (autre film publié sous le même nom) : classée en dernier, jamais par défaut.
func TestSourceViewsRuntimeMismatch(t *testing.T) {
	hd := func(id int64, kbps, secs int) movieSource {
		return movieSource{Version: source.Version{ID: id, Container: "mkv"},
			Tech: source.Tech{VideoCodec: "h264", Width: 1920, Height: 1080, Bitrate: kbps, Duration: secs}}
	}
	v := sourceViews([]movieSource{hd(1, 4209, 8552), hd(2, 5989, 5377)}, nil, deviceCaps{}, 142*60)
	if len(v) != 2 || v[0].ID != 1 || !v[0].Default || v[1].Label != "HD 1080p · 1 h 30" {
		t.Fatalf("versions : %+v", v)
	}
}

// Conseil quand le navigateur ne lit pas le HEVC : adapté à l'appareil.
func TestHevcAdvice(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:140.0) Gecko/20100101 Firefox/140.0": "Firefox",
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/140.0 Safari/537.36":    "Linux",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/140.0":        "Edge",
	} {
		if got := hevcAdvice(ua); !strings.Contains(got, want) {
			t.Errorf("%s : %q", ua, got)
		}
	}
}

// Navigateur sans HEVC : une version H.264 passe devant une version HEVC (lue sans transcodage), si elle existe.
func TestPickPrefersH264WithoutHEVC(t *testing.T) {
	src := func(id int64, codec string, w, h, kbps int) movieSource {
		return movieSource{Version: source.Version{ID: id, Container: "mkv"}, Tech: source.Tech{VideoCodec: codec, Width: w, Height: h, Bitrate: kbps}}
	}
	srcs := []movieSource{src(1, "hevc", 1920, 1080, 6000), src(2, "h264", 1920, 1080, 4000)}
	if v := sourceViews(srcs, nil, deviceCaps{}, 0); !v[0].Default || v[0].ID != 1 {
		t.Fatalf("navigateur avec HEVC : %+v", v)
	}
	v := sourceViews(srcs, nil, deviceCaps{noHEVC: true}, 0)
	for _, x := range v {
		if x.Default && x.ID != 2 {
			t.Fatalf("sans HEVC, la version H.264 attendue : %+v", v)
		}
	}
	if c := capsOf(httptest.NewRequest("GET", "/x?hevc=0", nil)); !c.noHEVC {
		t.Fatal("hevc=0 non lu")
	}
}
