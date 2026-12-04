package api

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"kinoria/internal/play"
)

// Old codecs no browser plays are transcoded (ticket #157); without a GPU, the error says what to do instead.
func TestVideoPlan(t *testing.T) {
	s := &Server{}
	s.hw.Store(&play.HW{Available: true})
	req := httptest.NewRequest("GET", "/api/play/1", nil)
	for codec, want := range map[string]bool{"mpeg2video": true, "vc1": true, "mpeg4": true, "h264": false, "hevc": false, "": false} {
		if got, err := s.videoPlan(req, codec); got != want || err != nil {
			t.Errorf("%q: transcode %v, err %v; want %v", codec, got, err, want)
		}
	}
	if got, _ := s.videoPlan(httptest.NewRequest("GET", "/api/play/1?hevc=0", nil), "hevc"); !got {
		t.Error("HEVC the browser cannot decode: not transcoded")
	}

	s.hw.Store(&play.HW{Message: "pas de GPU"})
	_, err := s.videoPlan(req, "vc1")
	var nt errNoTranscode
	if !errors.As(err, &nt) || !strings.Contains(err.Error(), "vidéo VC-1") || !strings.Contains(err.Error(), "Kinoria TV ou iPhone") {
		t.Fatalf("no GPU: %v", err)
	}
	if en := translateEN(err.Error()); !strings.HasPrefix(en, "Browsers can't play this movie's VC-1 video") || !strings.Contains(en, "Kinoria TV or iPhone app") {
		t.Fatalf("English: %q", en)
	}
}
