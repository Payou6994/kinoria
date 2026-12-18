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
		{"FR | Amélie (2001)", "|FR| 1080P", `{"container":"mkv","videoCodec":"png","width":3840,"height":2160}`, ""}, // cover art, not the video
	}
	for _, c := range cases {
		if got := strings.Join(StreamQuality(c.name, c.cat, c.tech), ","); got != c.want {
			t.Errorf("%s / %s: %q, want %q", c.name, c.cat, got, c.want)
		}
	}
}

func TestStreamQualityChecked(t *testing.T) {
	cases := []struct{ name, tech, want string }{
		{"FILM 4K HDR", `{"videoCodec":"h264","width":1920,"height":1080,"checked":1700000000}`, ""},
		{"FILM", `{"videoCodec":"hevc","width":3840,"height":2160,"measuredBitrate":5000,"checked":1700000000}`, ""},
		{"FILM", `{"videoCodec":"hevc","width":3840,"height":2160,"hdr":"HDR10","measuredBitrate":20000,"checked":1700000000}`, "4k,hdr"},
		{"FILM ATMOS 4K", `{"videoCodec":"h264","width":1920,"height":1080,"checked":1700000000}`, "atmos"},
	}
	for _, c := range cases {
		if got := strings.Join(StreamQuality(c.name, "", c.tech), ","); got != c.want {
			t.Errorf("%s / %s: %q, want %q", c.name, c.tech, got, c.want)
		}
	}
}
