package play

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"kinoria/internal/source"
)

// Live TV: a channel's stream (endless MPEG-TS) is converted on the fly into fragmented MP4 that any browser
// plays. The video is copied as is (mostly H.264), only the audio goes to AAC (original channels). The
// native player of Kinoria TV gets the original stream instead (ServeLiveDirect).

// LiveArgs builds the ffmpeg command for a channel, read from standard input (MPEG-TS stream of the shared
// broadcast). No seeking: playback always starts from live. joining: the viewer joins a broadcast
// in progress; its stream starts in the middle of a group of pictures, the analysis must reach the next
// complete picture (video parameters).
func LiveArgs(joining bool) []string {
	return append(liveInput(joining, nil),
		"-map", "0:v:0?", "-map", "0:a:0?",
		"-c:v", "copy",
		// Audio as AAC without reducing channels: the 5.1 of an HD channel stays 5.1 (played by all browsers),
		// stereo stays stereo.
		"-c:a", "aac", "-b:a", "384k",
		"-sn", "-dn", "-map_chapters", "-1",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4", "pipe:1")
}

// liveInput: the channel read from standard input, after the GPU options (hw).
func liveInput(joining bool, hw []string) []string {
	// Shortened stream analysis (5 s by default): a channel that opens starts on a complete picture, its tracks
	// are known within 2 s.
	probe, analyze := "2000000", "2000000"
	if joining {
		probe, analyze = "16000000", "6000000"
	}
	args := append([]string{"-hide_banner", "-loglevel", "info", "-nostats"}, hw...)
	return append(args,
		// Broadcast stream: timestamps rebuilt and damaged packets dropped rather than stopping the conversion.
		"-fflags", "+genpts+discardcorrupt",
		"-probesize", probe, "-analyzeduration", analyze,
		"-f", "mpegts", "-i", "pipe:0")
}

// LiveOpts: what the browser and the server can do for a channel.
type LiveOpts struct {
	GPU    bool   // VAAPI hardware available
	Device string // VAAPI device
	NoHEVC bool   // the browser cannot decode HEVC (?hevc=0)
}

// liveTranscode tells whether the browser needs the channel converted by the GPU: interlaced picture (combing in
// every browser), a codec no browser plays (MPEG-2), HEVC the browser cannot decode.
func liveTranscode(f FileInfo, o LiveOpts) bool {
	return o.GPU && (f.Interlaced || LegacyVideo(f.VideoCodec) != "" || f.VideoCodec == "hevc" && o.NoHEVC)
}

// LiveTranscodeArgs converts a channel to H.264 with the GPU: deinterlaced at the field rate (50i → 50p, the
// motion of sport and news kept), brought to 1080p at most; audio as LiveArgs.
func LiveTranscodeArgs(joining bool, device string, f FileInfo) []string {
	var hw, filters []string
	if LegacyVideo(f.VideoCodec) != "" {
		hw = []string{"-init_hw_device", "vaapi=va:" + device, "-filter_hw_device", "va"}
		filters = append(filters, "format=nv12", "hwupload")
	} else {
		hw = []string{"-hwaccel", "vaapi", "-hwaccel_device", device, "-hwaccel_output_format", "vaapi"}
	}
	if f.Interlaced {
		filters = append(filters, "deinterlace_vaapi=rate=field")
	}
	scale := "scale_vaapi=format=nv12"
	w, h := TranscodeOpts{Width: f.Width, Height: f.Height}.target()
	if w > 0 && (w != f.Width || h != f.Height) {
		scale = fmt.Sprintf("scale_vaapi=w=%d:h=%d:format=nv12", w, h)
	}
	filters = append(filters, scale)
	rate, peak, buf := rates(h)
	return append(liveInput(joining, hw),
		"-map", "0:v:0", "-map", "0:a:0?",
		"-vf", strings.Join(filters, ","),
		"-c:v", "h264_vaapi", "-profile:v", "high", "-b:v", rate, "-maxrate", peak, "-bufsize", buf, "-g", "100",
		"-c:a", "aac", "-b:a", "384k",
		"-sn", "-dn", "-map_chapters", "-1",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4", "pipe:1")
}

// ServeLive converts a channel for the browser, until the viewer leaves it. The stream comes from the
// channel's shared broadcast (key): open is only called if nobody is watching it already.
//
// The video is copied, unless the channel needs the GPU (liveTranscode): what ffmpeg described of it is remembered
// for the next viewing (the first one copies, the stream is only known once opened). A GPU conversion that fails
// before sending anything falls back to the copy, on the same broadcast.
func (p *Player) ServeLive(w http.ResponseWriter, r *http.Request, key string, open OpenLive, o LiveOpts) error {
	sub, err := p.hub.Join(r.Context(), key, open)
	if err != nil {
		return err
	}
	defer sub.Close()
	return p.convertLive(w, r, key, sub, sub.Joined(), o)
}

// convertLive converts an MPEG-TS stream read from in (joining: it starts midway).
func (p *Player) convertLive(w http.ResponseWriter, r *http.Request, key string, in io.Reader, joining bool, o LiveOpts) error {
	remember := func(head string) {
		if f := parseFile(head); f.VideoCodec != "" {
			p.formats.Store("live:"+key, f)
		}
	}
	if v, ok := p.formats.Load("live:" + key); ok && liveTranscode(v.(FileInfo), o) {
		w.Header().Set("Kinoria-Video", "gpu") // what the server chose, for diagnosis
		wrote, err := runFFmpegInput(w, r, "live transcode", 0, LiveTranscodeArgs(joining, o.Device, v.(FileInfo)), remember, in, nil)
		if wrote || err == nil || r.Context().Err() != nil || errors.Is(err, source.ErrBusy) {
			return err
		}
		slog.Warn("live: GPU conversion failed, video copied", "err", err)
		w.Header().Set("Kinoria-Video", "copy")
		_, err = runFFmpegInput(w, r, "live", 0, LiveArgs(true), remember, in, nil)
		return err
	}
	w.Header().Set("Kinoria-Video", "copy")
	_, err := runFFmpegInput(w, r, "live", 0, LiveArgs(joining), remember, in, nil)
	return err
}

// ServeLiveDirect sends the channel as is (MPEG-TS of the shared broadcast) to the native player of Kinoria TV:
// original audio (AC3, E-AC3 5.1), interlaced picture deinterlaced by the TV, no conversion. Always a single
// provider connection: the player joins the channel's broadcast like the other viewers.
func (p *Player) ServeLiveDirect(w http.ResponseWriter, r *http.Request, key string, open OpenLive) error {
	sub, err := p.hub.Join(r.Context(), key, open)
	if err != nil {
		return err
	}
	defer sub.Close()
	stop := context.AfterFunc(r.Context(), func() { _ = sub.Close() }) // viewer gone: playback stops
	defer stop()
	return sendLive(w, r, sub)
}

// sendLive sends an MPEG-TS stream as is, until its end or the viewer's departure.
func sendLive(w http.ResponseWriter, r *http.Request, in io.Reader) error {
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "no-store")
	fw := &flushWriter{w: w, rc: http.NewResponseController(w)}
	_, err := io.Copy(fw, in)
	if r.Context().Err() != nil {
		return nil
	}
	return err
}
