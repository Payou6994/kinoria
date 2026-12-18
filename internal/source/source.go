// Package source defines what Kinoria expects from a source of movies and series (catalogue, details, episodes, streams), whatever
// the server behind it (Xtream Codes today, see docs/conception-sources.md).
package source

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// ErrBusy: the source refuses playback because no provider connection is free.
var ErrBusy = errors.New("toutes les connexions du fournisseur sont occupées")

// Unavailable: the provider refuses or cannot find the stream (HTTP 403, 404…); the message is shown as is.
type Unavailable struct{ Msg string }

func (u Unavailable) Error() string { return u.Msg }

// Source is a source of movies and series.
// Methods marked "provider" may query the provider: they are only called on a user's request and their result is
// cached by Kinoria.
type Source interface {
	// Kind names the source type ("xtream").
	Kind() string
	// Each walks the catalogue of one type ("movie" or "series") in batches; total is the announced count.
	Each(ctx context.Context, kind string, fn func(items []Item, total int) error) error
	// Versions lists the versions of a movie (same movie, published several times by the provider).
	Versions(ctx context.Context, movieKey int64) ([]Version, error)
	// Tech returns the technical details of a movie, or of a specific version (versionID ≠ 0). Provider.
	Tech(ctx context.Context, movieKey, versionID int64) (Tech, error)
	// Episodes lists the episodes of a series, sorted by season then number. Provider.
	Episodes(ctx context.Context, seriesKey int64) ([]Episode, error)
	// Stream prepares playback of a movie or an episode. The returned stream may keep state (session) between two
	// partial requests: a seek then reuses the same provider connection.
	Stream(ref Ref) Stream
	// Image relays an image supplied by the source (episode thumbnails), so its address is not exposed to the browser.
	Image(ctx context.Context, url string) (*http.Response, error)
}

// Live is implemented by sources that offer live TV.
type Live interface {
	// Channels lists the account's channels (catalogue, no per-channel call).
	Channels(ctx context.Context) ([]Channel, error)
}

// Guide is implemented by sources that provide the programme guide (XMLTV).
type Guide interface {
	// Guide walks the channels and programmes of the guide (whole file, streamed). Provider.
	Guide(ctx context.Context, h GuideHandler) error
}

// GuideHandler receives the content of a guide: its channels (id and display names), then its programmes.
type GuideHandler struct {
	Channel   func(id string, names []string)
	Programme func(Programme) error
}

// Programme is a guide programme, linked to a channel by its guide id (Channel.EPGID).
type Programme struct {
	Channel     string
	Start, Stop time.Time
	Title       string
	Description string
	Category    string
}

// Channel is a live TV channel as the source describes it.
type Channel struct {
	Key      int64  // id at the source (stream_id)
	Num      int    // number at the provider (display order)
	Name     string // raw name at the provider
	Logo     string // logo address (relayed by Kinoria, never sent to the browser)
	EPGID    string // programme guide id
	Category string // provider category name
	Archive  bool   // catch-up available
}

// Stream opens a stream, relaying the Range header. The caller closes the response body.
type Stream interface {
	Open(ctx context.Context, rangeHeader string) (*http.Response, error)
}

// Item is a catalogue entry as the source describes it (names are cleaned up by Kinoria).
type Item struct {
	Key         int64 // id at the source
	UUID        string
	Name        string
	Year        int
	Description string
	Genres      string // separated by commas, slashes or vertical bars
	Rating      float64
	Poster      string
	TMDBID      string
	IMDBID      string
	Duration    int    // seconds
	Category    string // provider category name
	Container   string
	Added       time.Time // date added at the provider (zero if unknown)
	Modified    time.Time // series: last modification (zero if unknown)
}

// Ref designates what is played: a movie or an episode, and optionally a specific version.
type Ref struct {
	Kind      string // "movie", "episode", "live" or "timeshift"
	ID        string // stream id at the source
	Version   string // forced version (stream_id); empty: the source chooses
	Container string // file extension (Xtream sources: part of the address)
	// Start, Minutes: a programme replayed from the provider's archive (Kind "timeshift", ID = the channel): where
	// it starts and how many minutes to send.
	Start   time.Time
	Minutes int
}

// Version is a publication of a movie at the provider (category "4K DOLBY VISION", "DRAME"…).
// The JSON tags are those of the existing cache.
type Version struct {
	ID        int64  `json:"relationId"` // id of the version at the source
	StreamID  string `json:"streamId"`   // value of Ref.Version to play it
	Container string `json:"container"`
	Category  string `json:"category,omitempty"`
	Name      string `json:"name,omitempty"`
}

// Episode describes a series episode.
type Episode struct {
	ID        int64   `json:"id"`
	UUID      string  `json:"uuid"`
	Season    int     `json:"season"`
	Number    int     `json:"number"`
	Name      string  `json:"name"`
	Plot      string  `json:"plot,omitempty"`
	Duration  int     `json:"duration,omitempty"`
	Image     string  `json:"image,omitempty"`
	AirDate   string  `json:"airDate,omitempty"`
	Rating    float64 `json:"rating,omitempty"`
	Container string  `json:"container"`
	Tech      *Tech   `json:"tech,omitempty"` // technical details declared by the source with the episode list
}

// Tech gathers a movie's technical characteristics as declared by the provider.
type Tech struct {
	Container  string `json:"container"`
	VideoCodec string `json:"videoCodec,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	HDR        string `json:"hdr,omitempty"`
	// DVProfile: Dolby Vision profile read from the file (5: Dolby Vision only; 7, 8: HDR10 or HLG base layer that
	// any HDR screen shows). 0 if unknown.
	DVProfile  int    `json:"dvProfile,omitempty"`
	FrameRate  string `json:"frameRate,omitempty"`
	AudioCodec string `json:"audioCodec,omitempty"`
	// AudioProfile: audio profile reported by the source ("DTS-HD MA", "Dolby TrueHD + Dolby Atmos"…).
	AudioProfile string `json:"audioProfile,omitempty"`
	// Audio: all audio tracks declared by the source (AudioCodec, AudioProfile and Channels describe the first one).
	Audio    []AudioTrack `json:"audio,omitempty"`
	Channels int          `json:"channels,omitempty"`
	Bitrate  int          `json:"bitrate,omitempty"`
	Duration int          `json:"duration,omitempty"`
	// Checked: unix time of the header probe. Once set, the sheet comes from the file itself and is trusted
	// over the title and category.
	Checked int64 `json:"checked,omitempty"`
	// MeasuredBitrate: kb/s computed from the probed file size and duration. 0 when the provider gives no size.
	MeasuredBitrate int `json:"measuredBitrate,omitempty"`
	// ClaimedHDR: HDR announced by the provider when the file contradicts it.
	ClaimedHDR string `json:"claimedHdr,omitempty"`
}

// AudioTrack is an audio track of the technical details.
type AudioTrack struct {
	Codec    string `json:"codec,omitempty"`
	Profile  string `json:"profile,omitempty"` // "DTS-HD MA", "Dolby TrueHD + Dolby Atmos"…
	Channels int    `json:"channels,omitempty"`
	Lang     string `json:"lang,omitempty"` // ISO 639-2 code declared in the file
	Title    string `json:"title,omitempty"`
}

// CoverCodecs: still-image codecs. Some providers report the file's cover art instead of the video.
var CoverCodecs = map[string]bool{"png": true, "mjpeg": true, "jpeg": true, "bmp": true, "gif": true, "webp": true}

// Clean removes from technical details the "video" that was only the cover art (details saved before this fix).
func (t Tech) Clean() Tech {
	if CoverCodecs[t.VideoCodec] {
		t.VideoCodec, t.Width, t.Height, t.HDR, t.FrameRate = "", 0, 0, "", ""
	}
	return t
}
