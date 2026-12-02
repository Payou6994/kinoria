package play

import (
	"context"
	"io"
	"net/http"
)

// Live TV: a channel's stream (endless MPEG-TS) is converted on the fly into fragmented MP4 that any browser
// plays. The video is copied as is (mostly H.264), only the audio goes to AAC (original channels). The
// native player of Kinoria TV gets the original stream instead (ServeLiveDirect).

// LiveArgs builds the ffmpeg command for a channel, read from standard input (MPEG-TS stream of the shared
// broadcast). No seeking: playback always starts from live. joining: the viewer joins a broadcast
// in progress; its stream starts in the middle of a group of pictures, the analysis must reach the next
// complete picture (video parameters).
func LiveArgs(joining bool) []string {
	// Shortened stream analysis (5 s by default): a channel that opens starts on a complete picture, its tracks
	// are known within 2 s.
	probe, analyze := "2000000", "2000000"
	if joining {
		probe, analyze = "16000000", "6000000"
	}
	return []string{"-hide_banner", "-loglevel", "info", "-nostats",
		// Broadcast stream: timestamps rebuilt and damaged packets dropped rather than stopping the conversion.
		"-fflags", "+genpts+discardcorrupt",
		"-probesize", probe, "-analyzeduration", analyze,
		"-f", "mpegts", "-i", "pipe:0",
		"-map", "0:v:0?", "-map", "0:a:0?",
		"-c:v", "copy",
		// Audio as AAC without reducing channels: the 5.1 of an HD channel stays 5.1 (played by all browsers),
		// stereo stays stereo.
		"-c:a", "aac", "-b:a", "384k",
		"-sn", "-dn", "-map_chapters", "-1",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4", "pipe:1"}
}

// ServeLive converts a channel for the browser, until the viewer leaves it. The stream comes from the
// channel's shared broadcast (key): open is only called if nobody is watching it already.
func (p *Player) ServeLive(w http.ResponseWriter, r *http.Request, key string, open func() (io.ReadCloser, func(), error)) error {
	sub, err := p.hub.Join(key, open)
	if err != nil {
		return err
	}
	defer sub.Close()
	_, err = runFFmpegInput(w, r, "live", 0, LiveArgs(sub.Joined()), nil, sub)
	return err
}

// ServeLiveDirect sends the channel as is (MPEG-TS of the shared broadcast) to the native player of Kinoria TV:
// original audio (AC3, E-AC3 5.1), interlaced picture deinterlaced by the TV, no conversion. Always a single
// provider connection: the player joins the channel's broadcast like the other viewers.
func (p *Player) ServeLiveDirect(w http.ResponseWriter, r *http.Request, key string, open func() (io.ReadCloser, func(), error)) error {
	sub, err := p.hub.Join(key, open)
	if err != nil {
		return err
	}
	defer sub.Close()
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "no-store")
	fw := &flushWriter{w: w, rc: http.NewResponseController(w)}
	stop := context.AfterFunc(r.Context(), func() { _ = sub.Close() }) // viewer gone: playback stops
	defer stop()
	_, err = io.Copy(fw, sub)
	if r.Context().Err() != nil {
		return nil
	}
	return err
}

// LiveViewers returns the number of viewers of a channel (0: not broadcast, opening it will take a connection).
func (p *Player) LiveViewers(key string) int { return p.hub.Viewers(key) }
