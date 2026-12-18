// Package patterns holds the test patterns bundled with Kinoria (5.1 sound, HDR10, Dolby Vision, frame rates) and
// a minimal source that serves them like a provider would, so the play package reads them without any provider
// connection. The files are made by make.ps1 (synthetic pictures and voice) and embedded in the binary.
package patterns

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"time"

	"kinoria/internal/source"
)

//go:embed files
var files embed.FS

// Pattern describes a test pattern. Title, Chip, Detail and Look are shown as is (French).
type Pattern struct {
	ID        string `json:"id"`
	Group     string `json:"group"`  // "sound", "picture" or "motion"
	Title     string `json:"title"`  // e.g. "Son 5.1 · Dolby Digital Plus"
	Chip      string `json:"chip"`   // short badge before the detail, e.g. "E-AC3"
	Detail    string `json:"detail"` // technical line after the chip, e.g. "5.1 · 640 kb/s"
	Look      string `json:"look"`   // what the user should see or hear
	Container string `json:"container"`
	Duration  int    `json:"duration"` // seconds
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	HDR       string `json:"hdr,omitempty"`       // "HDR10", "Dolby Vision" or empty (SDR)
	FrameRate string `json:"frameRate,omitempty"` // as Kinoria writes it elsewhere ("23,976")
	Audio     string `json:"audio,omitempty"`     // ffprobe codec name: "eac3", "ac3", "truehd"
	Channels  int    `json:"channels,omitempty"`
	// NotOnPhone: not offered on the iPhone (its screen does not change frame rate).
	NotOnPhone bool `json:"notOnPhone,omitempty"`
}

// catalog lists the patterns in display order. Texts follow the mock-up (docs/maquette-avant-premiere.html, « Tester
// mon installation »); each one needs its English entry in web/src/i18n/en/account.ts (checked by a test).
var catalog = []Pattern{
	{ID: "sound-eac3", Group: "sound", Title: "Son 5.1 · Dolby Digital Plus", Chip: "E-AC3", Detail: "5.1 · 640 kb/s",
		Look:      "Chaque canal annoncé sort du bon haut-parleur ; l'ampli affiche Dolby Digital Plus.",
		Container: "mkv", Duration: 28, Width: 1920, Height: 1080, FrameRate: "25", Audio: "eac3", Channels: 6},
	{ID: "sound-ac3", Group: "sound", Title: "Son 5.1 · Dolby Digital", Chip: "AC3", Detail: "5.1 · 640 kb/s",
		Look:      "Chaque canal annoncé sort du bon haut-parleur ; l'ampli affiche Dolby Digital.",
		Container: "mkv", Duration: 28, Width: 1920, Height: 1080, FrameRate: "25", Audio: "ac3", Channels: 6},
	{ID: "sound-truehd", Group: "sound", Title: "Son 5.1 · Dolby TrueHD", Chip: "TrueHD", Detail: "5.1 · sans perte",
		Look:      "Chaque canal annoncé sort du bon haut-parleur ; l'ampli affiche Dolby TrueHD, ou PCM multicanal si la TV décode le son.",
		Container: "mkv", Duration: 28, Width: 1920, Height: 1080, FrameRate: "25", Audio: "truehd", Channels: 6},
	{ID: "picture-hdr10", Group: "picture", Title: "Image · HDR10", Chip: "4K HEVC", Detail: "10 bits · 1000 nits",
		Look:      "Les cases restent distinctes jusqu'à 1000 nits (ou jusqu'au maximum de l'écran) ; en SDR, tout devient blanc dès 100.",
		Container: "mp4", Duration: 10, Width: 3840, Height: 2160, HDR: "HDR10", FrameRate: "24"},
	{ID: "picture-dv", Group: "picture", Title: "Image · Dolby Vision", Chip: "4K", Detail: "profil 8.1",
		Look:      "Même image que la mire HDR10, en Dolby Vision ; les cases restent distinctes jusqu'au maximum de l'écran. Certaines TV n'affichent aucun bandeau.",
		Container: "mp4", Duration: 10, Width: 3840, Height: 2160, HDR: "Dolby Vision", FrameRate: "24"},
	motion("motion-23976", "23,976", "24"),
	motion("motion-25", "25", "50"),
	motion("motion-50", "50", "50"),
	motion("motion-60", "60", "60"),
}

func motion(id, rate, hz string) Pattern {
	return Pattern{ID: id, Group: "motion", Title: "Fluidité " + rate + " i/s", Chip: "1080p", Detail: rate + " i/s",
		Look:      "La barre défile sans à-coups ; la TV passe à " + hz + " Hz.",
		Container: "mp4", Duration: 10, Width: 1920, Height: 1080, FrameRate: rate, NotOnPhone: true}
}

// All returns the patterns in display order.
func All() []Pattern {
	return append([]Pattern(nil), catalog...)
}

// Get returns the pattern with this id.
func Get(id string) (Pattern, bool) {
	for _, p := range catalog {
		if p.ID == id {
			return p, true
		}
	}
	return Pattern{}, false
}

// Tech returns the technical details of a pattern, as the play response gives them for a movie.
func Tech(p Pattern) source.Tech {
	t := source.Tech{Container: p.Container, VideoCodec: "h264", Width: p.Width, Height: p.Height, HDR: p.HDR,
		FrameRate: p.FrameRate, Duration: p.Duration}
	if p.HDR != "" {
		t.VideoCodec = "hevc"
	}
	if p.HDR == "Dolby Vision" {
		t.DVProfile = 8
	}
	if p.Audio != "" {
		t.AudioCodec, t.Channels = p.Audio, p.Channels
		t.AudioProfile = audioProfiles[p.Audio]
		t.Audio = []source.AudioTrack{{Codec: p.Audio, Profile: t.AudioProfile, Channels: p.Channels, Lang: "fre"}}
	}
	return t
}

var audioProfiles = map[string]string{"eac3": "Dolby Digital Plus", "ac3": "Dolby Digital", "truehd": "Dolby TrueHD"}

// openFile returns the embedded file of a pattern (an io.ReadSeeker). Note that Stream.Open buffers the requested range in memory (at most the file size,
// fine for these small files).
func openFile(id string) (fs.File, Pattern, error) {
	p, ok := Get(id)
	if !ok {
		return nil, Pattern{}, fmt.Errorf("mire inconnue : %q", id)
	}
	f, err := files.Open("files/" + p.ID + "." + p.Container)
	return f, p, err
}

// Source serves the patterns as a source.Source: only Stream is supported, the catalogue methods are not.
type Source struct{}

var _ source.Source = Source{}

// Kind names the source type.
func (Source) Kind() string { return "patterns" }

// Each is not supported: patterns are not part of the catalogue.
func (Source) Each(context.Context, string, func([]source.Item, int) error) error {
	return errors.ErrUnsupported
}

// Versions is not supported.
func (Source) Versions(context.Context, int64) ([]source.Version, error) {
	return nil, errors.ErrUnsupported
}

// Tech is not supported: use the package Tech function with the pattern.
func (Source) Tech(context.Context, int64, int64) (source.Tech, error) {
	return source.Tech{}, errors.ErrUnsupported
}

// Episodes is not supported.
func (Source) Episodes(context.Context, int64) ([]source.Episode, error) {
	return nil, errors.ErrUnsupported
}

// Image is not supported.
func (Source) Image(context.Context, string) (*http.Response, error) {
	return nil, errors.ErrUnsupported
}

// Stream serves the embedded file of the pattern ref.ID.
func (Source) Stream(ref source.Ref) source.Stream { return stream{id: ref.ID} }

type stream struct{ id string }

// modTime: a fixed date for Last-Modified (embedded files have none).
var modTime = time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)

// Open answers like an HTTP server holding the file: 200 with the whole file, 206 for a satisfiable range (with
// Content-Range and Content-Length), 416 otherwise.
func (s stream) Open(ctx context.Context, rangeHeader string) (*http.Response, error) {
	f, p, err := openFile(s.id)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		return nil, errors.New("fichier de mire illisible par plages")
	}
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/"+p.ID+"."+p.Container, nil)
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", contentTypes[p.Container])
	http.ServeContent(rec, req, p.ID+"."+p.Container, modTime, rs)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

var contentTypes = map[string]string{"mkv": "video/x-matroska", "mp4": "video/mp4"}
