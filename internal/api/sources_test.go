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
		t.Fatalf("2 versions expected (sources without hints hidden): %+v", v)
	}
	if v[0].ID != 1 || v[0].Label != "4K · Dolby Vision" || v[0].Default {
		t.Errorf("4K: %+v", v[0])
	}
	if v[1].ID != 4 || v[1].Label != "HD 1080p" || !v[1].Default {
		t.Errorf("HD by default: %+v", v[1])
	}

	// Only sources without hints: a single version offered, grouped.
	only := sourceViews(srcs[1:3], rules, deviceCaps{}, 0)
	if len(only) != 1 || only[0].Label != "Version standard" || !only[0].Default {
		t.Errorf("unknown sources: %+v", only)
	}

	vost := describe(movieSource{Version: source.Version{ID: 9, Category: "VOSTFR 1080P"}}, rules)
	if vost.Label != "HD 1080p · VOSTFR" {
		t.Errorf("VOSTFR: %+v", vost)
	}
}

// Native player (best): the default version is the best one, Dolby Vision included.
func TestSourceViewsBest(t *testing.T) {
	srcs := []movieSource{
		{Version: source.Version{ID: 1, Category: "FILMS 4K DOLBY VISION"}},
		{Version: source.Version{ID: 2, Category: "FILMS 1080P"}},
	}
	v := sourceViews(srcs, nil, deviceCaps{all: true}, 0)
	if len(v) != 2 || v[0].ID != 1 || !v[0].Default || v[1].Default {
		t.Fatalf("best: %+v", v)
	}
	if v := sourceViews(srcs, nil, deviceCaps{}, 0); v[0].Default || !v[1].Default {
		t.Fatalf("browser: %+v", v)
	}
}

// Ranking: resolution, then HDR, then bitrate, then audio; identical versions grouped, the others told apart.
func TestSourceViewsRanking(t *testing.T) {
	tech := func(hdr string, kbps int, codec, profile string, ch int) source.Tech {
		return source.Tech{VideoCodec: "hevc", Width: 3840, Height: 2160, HDR: hdr, Bitrate: kbps, AudioCodec: codec, AudioProfile: profile, Channels: ch}
	}
	srcs := []movieSource{
		{Version: source.Version{ID: 1, Container: "mkv"}, Tech: tech("", 60000, "truehd", "", 8)},
		{Version: source.Version{ID: 2, Container: "mkv"}, Tech: tech("HDR10", 15000, "eac3", "", 6)},
		{Version: source.Version{ID: 3, Container: "mkv"}, Tech: tech("HDR10", 60000, "aac", "", 2)},
		{Version: source.Version{ID: 4, Container: "mkv"}, Tech: tech("HDR10", 61000, "truehd", "Dolby TrueHD + Dolby Atmos", 8)},
		{Version: source.Version{ID: 5, Container: "mkv"}, Tech: tech("HDR10", 61500, "truehd", "Dolby TrueHD + Dolby Atmos", 8)}, // same file as 4
		{Version: source.Version{ID: 6, Container: "mkv"}, Tech: tech("Dolby Vision", 20000, "eac3", "", 6)},
	}
	v := sourceViews(srcs, nil, deviceCaps{all: true}, 0)
	var ids []int64
	for _, x := range v {
		ids = append(ids, x.ID)
	}
	want := []int64{6, 4, 3, 2, 1}
	if fmt.Sprint(ids) != fmt.Sprint(want) {
		t.Fatalf("order %v, want %v", ids, want)
	}
	if !v[0].Default {
		t.Errorf("Dolby Vision by default for the native player: %+v", v[0])
	}
	if v[1].Label != "4K · HDR10 · Dolby TrueHD Atmos 7.1" || v[2].Label != "4K · HDR10 · AAC stéréo" {
		t.Errorf("labels: %q, %q", v[1].Label, v[2].Label)
	}
	if v[0].Label != "4K · Dolby Vision" || v[4].Label != "4K" {
		t.Errorf("unique labels without audio: %q, %q", v[0].Label, v[4].Label)
	}
	// 4K browser without Dolby Vision: the best 4K HDR10.
	if v := sourceViews(srcs, nil, deviceCaps{uhd: true}, 0); !v[1].Default {
		t.Errorf("caps 4k: %+v", v)
	}
}

func TestCapsOf(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/titles/1/sources?caps=4k,dv", nil)
	if c := capsOf(r); !c.uhd || !c.dv || c.all {
		t.Errorf("caps: %+v", c)
	}
	r = httptest.NewRequest("GET", "/api/titles/1/sources?best=1", nil)
	if c := capsOf(r); !c.all {
		t.Errorf("best: %+v", c)
	}
}

// Same picture, same audio, different bitrates: the label shows the bitrate, not the audio that does not tell them apart.
func TestSourceViewsBitrateLabel(t *testing.T) {
	hd := func(id int64, kbps int) movieSource {
		return movieSource{Version: source.Version{ID: id, Container: "mkv"},
			Tech: source.Tech{VideoCodec: "h264", Width: 1920, Height: 1080, Bitrate: kbps, AudioCodec: "ac3", Channels: 6}}
	}
	v := sourceViews([]movieSource{hd(1, 4209), hd(2, 5989), hd(3, 4300)}, nil, deviceCaps{}, 0)
	if len(v) != 2 || v[0].Label != "HD 1080p · 6,0 Mb/s" || v[1].Label != "HD 1080p · 4,2 Mb/s" || !v[0].Default {
		t.Fatalf("versions: %+v", v)
	}
}

// Version whose duration differs widely from the movie (another movie published under the same name): ranked last, never the default.
func TestSourceViewsRuntimeMismatch(t *testing.T) {
	hd := func(id int64, kbps, secs int) movieSource {
		return movieSource{Version: source.Version{ID: id, Container: "mkv"},
			Tech: source.Tech{VideoCodec: "h264", Width: 1920, Height: 1080, Bitrate: kbps, Duration: secs}}
	}
	v := sourceViews([]movieSource{hd(1, 4209, 8552), hd(2, 5989, 5377)}, nil, deviceCaps{}, 142*60)
	if len(v) != 2 || v[0].ID != 1 || !v[0].Default || v[1].Label != "HD 1080p · 1 h 30" {
		t.Fatalf("versions: %+v", v)
	}
}

// Advice when the browser cannot play HEVC: tailored to the device.
func TestHevcAdvice(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:140.0) Gecko/20100101 Firefox/140.0": "Firefox",
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/140.0 Safari/537.36":    "Linux",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/140.0":        "Edge",
	} {
		if got := hevcAdvice(ua); !strings.Contains(got, want) {
			t.Errorf("%s: %q", ua, got)
		}
	}
}

// Browser without HEVC: an H.264 version goes ahead of an HEVC version (played without transcoding), if there is one.
func TestPickPrefersH264WithoutHEVC(t *testing.T) {
	src := func(id int64, codec string, w, h, kbps int) movieSource {
		return movieSource{Version: source.Version{ID: id, Container: "mkv"}, Tech: source.Tech{VideoCodec: codec, Width: w, Height: h, Bitrate: kbps}}
	}
	srcs := []movieSource{src(1, "hevc", 1920, 1080, 6000), src(2, "h264", 1920, 1080, 4000)}
	if v := sourceViews(srcs, nil, deviceCaps{}, 0); !v[0].Default || v[0].ID != 1 {
		t.Fatalf("browser with HEVC: %+v", v)
	}
	v := sourceViews(srcs, nil, deviceCaps{noHEVC: true}, 0)
	for _, x := range v {
		if x.Default && x.ID != 2 {
			t.Fatalf("without HEVC, the H.264 version expected: %+v", v)
		}
	}
	if c := capsOf(httptest.NewRequest("GET", "/x?hevc=0", nil)); !c.noHEVC {
		t.Fatal("hevc=0 not read")
	}
}

// A native player on a screen without Dolby Vision: profile 5 (no HDR10 base) is avoided when another
// version exists, and so is profile 7 (Android has no decoder for it there: black picture); profile 8 stays allowed, and a Dolby Vision screen keeps the best version.
func TestNoDolbyVisionScreen(t *testing.T) {
	dv5 := sourceView{ID: 1, Resolution: "4K", HDR: "Dolby Vision", dvProfile: 5}
	dvUnknown := sourceView{ID: 2, Resolution: "4K", HDR: "Dolby Vision"}
	dv8 := sourceView{ID: 3, Resolution: "4K", HDR: "Dolby Vision", dvProfile: 8}
	hdr10 := sourceView{ID: 4, Resolution: "4K", HDR: "HDR10"}
	noDV := deviceCaps{all: true, noDV: true}
	if i := noDV.pick([]sourceView{dv5, dvUnknown, hdr10}); i != 2 {
		t.Fatalf("no Dolby Vision: picked %d, want the HDR10 version", i)
	}
	if i := noDV.pick([]sourceView{dv5, dv8, hdr10}); i != 1 {
		t.Fatalf("profile 8 shows its HDR10 base: picked %d", i)
	}
	if i := (deviceCaps{all: true}).pick([]sourceView{dv5, hdr10}); i != 0 {
		t.Fatalf("Dolby Vision screen: picked %d", i)
	}
	dv7 := sourceView{ID: 7, Resolution: "4K", HDR: "Dolby Vision", dvProfile: 7}
	if i := noDV.pick([]sourceView{dv7, hdr10}); i != 1 {
		t.Fatalf("profile 7 without its decoder: picked %d", i)
	}
	if i := noDV.pick([]sourceView{dv5}); i != 0 {
		t.Fatalf("only version: picked %d", i)
	}
	// Named Dolby Vision, profile unknown, but the stream signals PQ (La Liste de Schindler): it has an
	// HDR10 base, the 4K is kept instead of falling back to the 1080p SDR version.
	pq := sourceView{ID: 5, Resolution: "4K", HDR: "Dolby Vision", pqBase: true}
	sdr := sourceView{ID: 6, Resolution: "1080p"}
	if i := noDV.pick([]sourceView{pq, sdr}); i != 0 {
		t.Fatalf("Dolby Vision with a PQ base: picked %d", i)
	}
	if i := noDV.pick([]sourceView{dvUnknown, sdr}); i != 1 {
		t.Fatalf("Dolby Vision of unknown base: picked %d", i)
	}
	if v := describe(movieSource{Version: source.Version{Category: "|FR| 4K DOLBY VISION"}, Tech: source.Tech{VideoCodec: "hevc", Width: 3840, Height: 2076, HDR: "HDR10"}}, nil); v.HDR != "Dolby Vision" || !v.pqBase {
		t.Fatalf("describe: %+v", v)
	}
	r := httptest.NewRequest("GET", "/?best=1&dv=0", nil)
	if c := capsOf(r); !c.all || !c.noDV {
		t.Fatalf("capsOf: %+v", c)
	}
}

// At the same resolution and HDR, lossless audio goes before a slightly heavier version with lossy audio (#157).
func TestLosslessBeforeBitrate(t *testing.T) {
	remux := sourceView{ID: 1, res: 40, hdr: 2, Bitrate: 60000, sound: 8, lossless: true}
	encode := sourceView{ID: 2, res: 40, hdr: 2, Bitrate: 70000, sound: 7}
	if !better(remux, encode) || better(encode, remux) {
		t.Fatal("lossless audio should rank first")
	}
	if !losslessAudio("dts", "DTS-HD MA") || losslessAudio("dts", "DTS") || losslessAudio("eac3", "Dolby Digital Plus + Dolby Atmos") {
		t.Fatal("losslessAudio")
	}
	// Resolution and HDR still come first.
	if better(sourceView{res: 25, lossless: true}, sourceView{res: 40}) {
		t.Fatal("1080p lossless before 4K")
	}
}

func checkedVer(name string, tc source.Tech) movieSource {
	tc.Checked = 1700000000
	return movieSource{Version: source.Version{ID: 1, Name: name, Container: "mkv"}, Tech: tc, HasTech: true}
}

func hasVerdict(v sourceView, want string) bool {
	for _, x := range v.Verdict {
		if x == want {
			return true
		}
	}
	return false
}

func TestDescribeCheckedIgnoresName(t *testing.T) {
	v := describe(checkedVer("FILM 4K HDR", source.Tech{VideoCodec: "h264", Width: 1920, Height: 1080}), nil)
	if v.Resolution != "1080p" || v.HDR != "" {
		t.Errorf("name must not count once checked: %q %q", v.Resolution, v.HDR)
	}
	if !hasVerdict(v, "no-hdr") {
		t.Errorf("no-hdr verdict expected: %v", v.Verdict)
	}
}

func TestDescribeFake4K(t *testing.T) {
	v := describe(checkedVer("FILM", source.Tech{VideoCodec: "hevc", Width: 3840, Height: 2160, MeasuredBitrate: 5000}), nil)
	if v.Resolution != "4K" || v.res != 30 {
		t.Errorf("fake 4K keeps its label but ranks as 1080p: %q %d", v.Resolution, v.res)
	}
	if !hasVerdict(v, "fake-4k") || !hasVerdict(v, "low-bitrate") || v.MeasuredBitrate != 5000 {
		t.Errorf("verdict: %v, measured %d", v.Verdict, v.MeasuredBitrate)
	}
}

func TestDescribeRealVerdicts(t *testing.T) {
	v := describe(checkedVer("FILM", source.Tech{VideoCodec: "hevc", Width: 3840, Height: 2160, HDR: "HDR10", MeasuredBitrate: 20000}), nil)
	if !hasVerdict(v, "4k-ok") || !hasVerdict(v, "hdr-ok") || v.res != 40 {
		t.Errorf("verdict: %v res %d", v.Verdict, v.res)
	}
}

func TestBetterRealOverFake4K(t *testing.T) {
	fake := describe(checkedVer("A", source.Tech{VideoCodec: "hevc", Width: 3840, Height: 2160, MeasuredBitrate: 5000}), nil)
	real := describe(checkedVer("B", source.Tech{VideoCodec: "hevc", Width: 1920, Height: 1080, MeasuredBitrate: 9000}), nil)
	if !better(real, fake) || better(fake, real) {
		t.Error("a real 1080p must beat a fake 4K")
	}
}

func TestBetterMeasuredBitrate(t *testing.T) {
	a := describe(checkedVer("A", source.Tech{VideoCodec: "hevc", Width: 1920, Height: 1080, Bitrate: 10000, MeasuredBitrate: 4000}), nil)
	b := describe(checkedVer("B", source.Tech{VideoCodec: "hevc", Width: 1920, Height: 1080, Bitrate: 5000, MeasuredBitrate: 8000}), nil)
	if !better(b, a) || better(a, b) {
		t.Error("the measured bitrate must win over the declared one")
	}
}

func TestBetterTransitiveMixedChecks(t *testing.T) {
	a := checkedVer("A", source.Tech{VideoCodec: "hevc", Width: 1920, Height: 1080, Bitrate: 10000, MeasuredBitrate: 4000})
	a.ID = 1
	b := checkedVer("B", source.Tech{VideoCodec: "hevc", Width: 1920, Height: 1080, Bitrate: 5000, MeasuredBitrate: 8000})
	b.ID = 2
	c := movieSource{Version: source.Version{ID: 3, Name: "C", Container: "mkv"}, Tech: source.Tech{VideoCodec: "hevc", Width: 1920, Height: 1080, Bitrate: 7000}, HasTech: true}
	for _, in := range [][]movieSource{{a, b, c}, {c, b, a}, {b, a, c}, {a, c, b}} {
		got := sourceViews(in, nil, deviceCaps{}, 0)
		if len(got) != 3 || got[0].ID != 2 || got[1].ID != 3 || got[2].ID != 1 {
			t.Errorf("order must be B, C, A: %+v", got)
		}
	}
}

func TestSameFilePrefersChecked(t *testing.T) {
	tc := source.Tech{VideoCodec: "hevc", Width: 3840, Height: 2160, MeasuredBitrate: 5000, Bitrate: 5000}
	chk := checkedVer("A", tc)
	chk.ID = 1
	unTc := tc
	unTc.MeasuredBitrate = 0
	un := movieSource{Version: source.Version{ID: 2, Name: "A", Container: "mkv"}, Tech: unTc, HasTech: true}
	for _, in := range [][]movieSource{{chk, un}, {un, chk}} {
		got := sourceViews(in, nil, deviceCaps{}, 0)
		if len(got) != 1 || got[0].ID != 1 || !hasVerdict(got[0], "fake-4k") {
			t.Errorf("the checked copy must be kept: %+v", got)
		}
	}
}

func TestDescribeUncheckedUnchanged(t *testing.T) {
	v := describe(movieSource{Version: source.Version{ID: 1, Name: "FILM 4K HDR", Container: "mkv"}}, nil)
	if v.Resolution != "4K" || v.HDR != "HDR" || len(v.Verdict) != 0 {
		t.Errorf("unchecked keeps the name words: %q %q %v", v.Resolution, v.HDR, v.Verdict)
	}
}
