package catalog

import (
	"strings"
	"testing"
)

func TestStreamQuality(t *testing.T) {
	cases := []struct{ name, cat, tech, want string }{
		{"FR | Dune (2021)", "|FR| 4K DOLBY VISION", "", "4k,dv,hdr"},
		{"FR | Dune (2021) ATMOS", "|FR| FILMS", "", "atmos"},
		{"FR | Dune (2021)", "|FR| DRAME", `{"container":"mkv","videoCodec":"hevc","width":3840,"height":2160,"hdr":"HDR10","audio":[{"codec":"truehd","profile":"Dolby TrueHD + Dolby Atmos"}]}`, "4k,hdr,atmos"},
		{"FR | Amélie (2001)", "|FR| 1080P", `{"container":"mkv","videoCodec":"png","width":3840,"height":2160}`, ""}, // jaquette, pas la vidéo
	}
	for _, c := range cases {
		if got := strings.Join(StreamQuality(c.name, c.cat, c.tech), ","); got != c.want {
			t.Errorf("%s / %s : %q, attendu %q", c.name, c.cat, got, c.want)
		}
	}
}
