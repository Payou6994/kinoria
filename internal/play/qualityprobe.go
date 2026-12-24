package play

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"strings"

	"kinoria/internal/source"
)

// ErrNotOpened: the probe failed before asking the provider for the file; its connection was not used.
var ErrNotOpened = errors.New("provider not asked for the file")

// ProbeQuality reads the header of a version through the relay with ffprobe: what the file really is (resolution,
// HDR, tracks, duration) and its size in bytes (ffprobe's, else the one the relay learnt; 0 if the provider does not
// give it). An error that came before the provider was asked for the file wraps ErrNotOpened (or is ErrNoFFmpeg).
// When it returns, the relay's provider responses are closed (the registration's end waits for them).
func (p *Player) ProbeQuality(ctx context.Context, src source.Source, t source.Ref) (FileInfo, int64, error) {
	bin, err := exec.LookPath("ffprobe")
	if err != nil {
		return FileInfo{}, 0, ErrNoFFmpeg
	}
	input, target, done, err := p.relay.registerTarget(src, t, true)
	if err != nil {
		return FileInfo{}, 0, fmt.Errorf("%w: %v", ErrNotOpened, err)
	}
	defer done()
	out, err := exec.CommandContext(ctx, bin, "-v", "error", "-print_format", "json", "-show_format", "-show_streams", input).Output() // #nosec G204 -- fixed arguments, local relay address
	if err != nil {
		if !target.opened.Load() {
			return FileInfo{}, 0, fmt.Errorf("%w: %v", ErrNotOpened, err)
		}
		return FileInfo{}, 0, err
	}
	f, size, err := parseProbeJSON(out)
	if err == nil && size <= 0 {
		size = target.fileSize() // no format.size: the Content-Length (or Content-Range total) seen by the relay
	}
	return f, size, err
}

type probeStream struct {
	CodecName     string            `json:"codec_name"`
	Profile       string            `json:"profile"`
	CodecType     string            `json:"codec_type"`
	Width         int               `json:"width"`
	Height        int               `json:"height"`
	FieldOrder    string            `json:"field_order"`
	ColorTransfer string            `json:"color_transfer"`
	ChannelLayout string            `json:"channel_layout"`
	Channels      int               `json:"channels"`
	Tags          map[string]string `json:"tags"`
	Disposition   map[string]int    `json:"disposition"`
	SideDataList  []struct {
		Type      string `json:"side_data_type"`
		DVProfile int    `json:"dv_profile"`
	} `json:"side_data_list"`
}

// parseProbeJSON reads ffprobe's JSON ("-show_format -show_streams"). It applies the same rules as parseFile: first
// video that is not a cover art, HDR from the transfer or a Dolby Vision configuration record. The size is 0 when the
// provider does not announce it.
func parseProbeJSON(b []byte) (FileInfo, int64, error) {
	var doc struct {
		Streams []probeStream `json:"streams"`
		Format  struct {
			Duration string `json:"duration"`
			Size     string `json:"size"`
		} `json:"format"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return FileInfo{}, 0, err
	}
	var f FileInfo
	counts := map[string]int{}
	for _, s := range doc.Streams {
		switch s.CodecType {
		case "video":
			if f.VideoCodec != "" || s.Disposition["attached_pic"] == 1 {
				continue
			}
			f.VideoCodec, f.Width, f.Height = s.CodecName, s.Width, s.Height
			switch s.FieldOrder {
			case "tt", "bb", "tb", "bt":
				f.Interlaced = true
			}
			switch s.ColorTransfer {
			case "smpte2084":
				f.HDR = "HDR10"
			case "arib-std-b67":
				f.HDR = "HLG"
			}
			for _, sd := range s.SideDataList {
				if sd.Type == "DOVI configuration record" {
					f.HDR, f.DVProfile = "Dolby Vision", sd.DVProfile
				}
			}
		case "audio", "subtitle":
			t := Track{Kind: s.CodecType, Index: counts[s.CodecType], Lang: strings.ToLower(s.Tags["language"]), Codec: s.CodecName,
				Title: s.Tags["title"], Default: s.Disposition["default"] == 1, Forced: s.Disposition["forced"] == 1}
			counts[s.CodecType]++
			if s.CodecType == "audio" {
				t.Profile, t.Channels = s.Profile, s.ChannelLayout
				if t.Channels == "" && s.Channels > 0 {
					t.Channels = strconv.Itoa(s.Channels) + " channels"
				}
			}
			if t.Lang == "und" {
				t.Lang = ""
			}
			f.Tracks = append(f.Tracks, t)
		}
	}
	if d, err := strconv.ParseFloat(doc.Format.Duration, 64); err == nil && d > 0 {
		f.Duration = int(math.Round(d))
	}
	size, _ := strconv.ParseInt(doc.Format.Size, 10, 64)
	if size < 0 {
		size = 0
	}
	return f, size, nil
}
