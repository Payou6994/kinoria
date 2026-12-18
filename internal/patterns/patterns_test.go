package patterns

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"

	"kinoria/internal/source"
)

func TestCatalogFilesExist(t *testing.T) {
	if len(All()) != 9 {
		t.Fatalf("%d patterns, want 9", len(All()))
	}
	for _, p := range All() {
		b, err := files.ReadFile("files/" + p.ID + "." + p.Container)
		if err != nil || len(b) == 0 {
			t.Errorf("%s: embedded file missing or empty (%v)", p.ID, err)
		}
		if got, ok := Get(p.ID); !ok || got.ID != p.ID {
			t.Errorf("Get(%q) = %v, %v", p.ID, got, ok)
		}
		if p.Title == "" || p.Detail == "" || p.Look == "" {
			t.Errorf("%s: title, detail and look are required", p.ID)
		}
		switch p.Group {
		case "sound", "picture", "motion":
		default:
			t.Errorf("%s: unknown group %q", p.ID, p.Group)
		}
	}
	if _, ok := Get("nope"); ok {
		t.Error("Get of an unknown id should fail")
	}
}

func TestCatalogTotalSize(t *testing.T) {
	var total int64
	for _, p := range All() {
		total += size(t, p.ID)
	}
	if total > 20<<20 {
		t.Errorf("patterns weigh %d bytes, more than 20 MB", total)
	}
}

func size(t *testing.T, id string) int64 {
	t.Helper()
	p, _ := Get(id)
	b, err := files.ReadFile("files/" + id + "." + p.Container)
	if err != nil {
		t.Fatal(err)
	}
	return int64(len(b))
}

func open(t *testing.T, id, rng string) *http.Response {
	t.Helper()
	resp, err := Source{}.Stream(source.Ref{Kind: "pattern", ID: id}).Open(context.Background(), rng)
	if err != nil {
		t.Fatalf("Open(%q): %v", rng, err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestStreamRange(t *testing.T) {
	id := "sound-ac3"
	n := size(t, id)

	resp := open(t, id, "bytes=0-99")
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusPartialContent || len(b) != 100 || resp.ContentLength != 100 {
		t.Errorf("bytes=0-99: status %d, %d bytes, length %d", resp.StatusCode, len(b), resp.ContentLength)
	}
	if got, want := resp.Header.Get("Content-Range"), fmt.Sprintf("bytes 0-99/%d", n); got != want {
		t.Errorf("Content-Range %q, want %q", got, want)
	}
	if got := resp.Header.Get("Content-Length"); got != "100" {
		t.Errorf("Content-Length %q", got)
	}

	resp = open(t, id, "bytes=100-")
	b, _ = io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusPartialContent || int64(len(b)) != n-100 {
		t.Errorf("bytes=100-: status %d, %d bytes, want %d", resp.StatusCode, len(b), n-100)
	}
	if got, want := resp.Header.Get("Content-Range"), fmt.Sprintf("bytes 100-%d/%d", n-1, n); got != want {
		t.Errorf("Content-Range %q, want %q", got, want)
	}

	resp = open(t, id, fmt.Sprintf("bytes=%d-", n+10))
	if resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("range past the end: status %d, want 416", resp.StatusCode)
	}

	resp = open(t, id, "")
	b, _ = io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || int64(len(b)) != n || resp.ContentLength != n {
		t.Errorf("no range: status %d, %d bytes, length %d, want %d", resp.StatusCode, len(b), resp.ContentLength, n)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "video/x-matroska" {
		t.Errorf("Content-Type %q", ct)
	}
	if resp.Header.Get("Accept-Ranges") != "bytes" {
		t.Error("Accept-Ranges missing")
	}
}

func TestUnknownPattern(t *testing.T) {
	_, err := Source{}.Stream(source.Ref{ID: "nope"}).Open(context.Background(), "")
	if err == nil {
		t.Fatal("opening an unknown pattern should fail")
	}
}

func TestMotionNotOnPhone(t *testing.T) {
	motion := 0
	for _, p := range All() {
		if p.Group == "motion" {
			motion++
			if !p.NotOnPhone {
				t.Errorf("%s should not be offered on the iPhone", p.ID)
			}
		} else if p.NotOnPhone {
			t.Errorf("%s should be offered on the iPhone", p.ID)
		}
	}
	if motion != 4 {
		t.Errorf("%d motion patterns, want 4", motion)
	}
}

func TestSourceKindAndTech(t *testing.T) {
	var s source.Source = Source{}
	if s.Kind() != "patterns" {
		t.Errorf("Kind %q", s.Kind())
	}
	dv, _ := Get("picture-dv")
	tech := Tech(dv)
	if tech.VideoCodec != "hevc" || tech.HDR != "Dolby Vision" || tech.DVProfile != 8 || tech.Width != 3840 {
		t.Errorf("picture-dv tech %+v", tech)
	}
	truehd, _ := Get("sound-truehd")
	if tech := Tech(truehd); tech.AudioCodec != "truehd" || tech.Channels != 6 || len(tech.Audio) != 1 {
		t.Errorf("sound-truehd tech %+v", tech)
	}
	m, _ := Get("motion-23976")
	if tech := Tech(m); tech.FrameRate != "23,976" {
		t.Errorf("motion-23976 frame rate %q", tech.FrameRate)
	}
}

// The web app translates the catalogue's French texts through its English dictionary: every title, detail and look
// must be a key there. Chips (E-AC3, 4K HEVC, 1080p…) are rendered as is, not translated, so they are exempt.
func TestCatalogTextsTranslated(t *testing.T) {
	b, err := os.ReadFile("../../web/src/i18n/en/account.ts")
	if err != nil {
		t.Fatal(err)
	}
	dict := string(b)
	for _, p := range All() {
		for _, text := range []string{p.Title, p.Detail, p.Look} {
			if !strings.Contains(dict, strconv.Quote(text)+":") {
				t.Errorf("%s: no English entry for %q in web/src/i18n/en/account.ts", p.ID, text)
			}
		}
	}
}
