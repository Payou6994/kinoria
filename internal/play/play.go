// Package play relays the playback of a movie from the source: as is when the browser can play the file,
// otherwise remuxed into fragmented MP4 by ffmpeg (video copied, audio converted to AAC).
package play

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"kinoria/internal/source"
)

type Mode string

const (
	Direct    Mode = "direct"
	Remux     Mode = "remux"
	Transcode Mode = "transcode" // HEVC → H.264 by the GPU, for browsers that do not play HEVC
)

// Info describes how to play a title.
type Info struct {
	Mode      Mode   `json:"mode"`
	Container string `json:"container"`
	Video     string `json:"video,omitempty"`
}

// ErrNoFFmpeg: the file needs a conversion but ffmpeg is missing from the server.
var ErrNoFFmpeg = errors.New("ce fichier doit être converti, mais ffmpeg n'est pas installé sur le serveur")

// directContainers are played natively by browsers (with H.264/AAC, the most common case at providers).
var directContainers = map[string]bool{"mp4": true, "m4v": true}

type Player struct {
	mu     sync.Mutex
	cache  map[string]cachedInfo
	relay  relay
	tracks trackCache
	subs   subStore
	hub    Hub // live TV broadcasts (one connection per channel, shared)

	noTonemap sync.Map // files whose HDR could not be converted by the GPU (key: trackKey)
	formats   sync.Map // video seen by ffmpeg (FileInfo): files by trackKey, live channels by "live:" + key
	seeks     seekStarts

	// OnFile, if set, receives the file description made by ffmpeg when a conversion starts
	// (called separately, once per conversion): enough to correct the technical details of the version played. size is
	// the file size the provider announced (bytes, 0: unknown), for the measured bitrate.
	OnFile func(t source.Ref, f FileInfo, size int64)
}

type cachedInfo struct {
	info Info
	at   time.Time
}

// DirectContainer tells whether the browser plays this container without conversion.
func DirectContainer(ext string) bool { return directContainers[ext] }

func New() *Player { return &Player{cache: map[string]cachedInfo{}} }

// Probe determines a movie's playback mode from the extension known to the source (no provider call).
func (p *Player) Probe(ctx context.Context, src source.Source, uuid string, movieID int64) (Info, error) {
	p.mu.Lock()
	c, ok := p.cache[uuid]
	p.mu.Unlock()
	if ok && time.Since(c.at) < time.Hour {
		return c.info, nil
	}
	provs, err := src.Versions(ctx, movieID)
	if err != nil {
		return Info{}, err
	}
	ext := "mp4"
	if len(provs) > 0 {
		ext = provs[0].Container
	}
	info := Info{Mode: Remux, Container: ext}
	if directContainers[ext] {
		info.Mode = Direct
	}
	p.mu.Lock()
	p.cache[uuid] = cachedInfo{info, time.Now()}
	p.mu.Unlock()
	return info, nil
}

// rwTimeout: longest wait for data from the relay, in microseconds (ffmpeg's unit).
const rwTimeout = "60000000"

// RemuxArgs builds the ffmpeg command: start at start seconds, video copied, audio according to out (stereo AAC by
// default), fragmented MP4 on standard output.
// A copied video can only start on a keyframe, up to a few seconds before start: the audio starts on that same
// keyframe (-noaccurate_seek). Otherwise it started exactly at start, and the browser played the gap at the head of
// the audio track as if it were not there: the sound ran ahead of the picture by the distance to the keyframe
// . The playback therefore begins a little before the requested position, subtitles included (same
// ffmpeg process).
// The input is the address of the local relay (relay.go), which always accepts partial requests (Range).
// audio is the index of the wanted audio track (0: the first). The "info" log level makes ffmpeg describe
// the file's tracks at startup (see tracks.go), without a progress bar (-nostats).
func RemuxArgs(input string, start float64, audio int, out AudioOut) []string {
	args := []string{"-hide_banner", "-loglevel", "info", "-nostats", "-nostdin",
		"-reconnect", "1", "-reconnect_delay_max", "5", "-seekable", seekable(start),
		// No data for a minute (provider silent): ffmpeg gives up, the viewer gets an error and the connection is
		// freed, instead of an endless spinner holding it.
		"-rw_timeout", rwTimeout}
	if start > 0 {
		// -debug_ts: timestamps of the first packets, for the real start of the conversion (seekstart.go).
		args = append(args, "-debug_ts", "-noaccurate_seek", "-ss", strconv.FormatFloat(start, 'f', 3, 64))
	}
	args = append(args,
		"-i", input,
		"-map", "0:v:0", "-map", audioMap(audio),
		"-c:v", "copy")
	args = append(args, out.args()...)
	return append(args,
		"-sn", "-dn", "-map_chapters", "-1", // MKV chapters: in MP4, one more text track
		"-strict", "unofficial", // keeps the Dolby Vision description (dvcC, dvvC), dropped by default
		"-movflags", out.movflags(),
		"-f", "mp4", "pipe:1")
}

// TranscodeOpts describes the source video for transcoding (the movie's technical details).
type TranscodeOpts struct {
	Width, Height int
	HDR           bool     // HDR source (HDR10, HLG…): conversion to SDR
	Tonemap       bool     // hardware tone mapping (tonemap_vaapi); otherwise plain conversion to 8 bits
	Audio         int      // index of the audio track (0: the first)
	AudioOut      AudioOut // audio processing (stereo AAC by default)
	FPS           float64  // frames per second of the movie (0: unknown), for a keyframe every 2 s
	// SoftwareDecode: the source codec is decoded by ffmpeg (MPEG-2, VC-1, MPEG-4 Part 2…), then the
	// pictures are uploaded to the GPU for scaling and encoding: the GPU decoder may not know these codecs, and its
	// silent fallback to software would hand scale_vaapi pictures it cannot take.
	SoftwareDecode bool
}

// rates: target bitrate, maximum bitrate and buffer of the H.264 encoder depending on the picture height. Generous: the
// conversion serves a browser on the home network, and H.264 needs bitrate to keep the grain of a
// 4K movie brought down to 1080p; the maximum leaves room for busy scenes, the buffer covers two seconds.
func rates(h int) (target, peak, buf string) {
	switch {
	case h > 0 && h <= 576:
		return "3M", "4500k", "9M"
	case h > 0 && h <= 720:
		return "6M", "9M", "18M"
	}
	return "12M", "18M", "36M"
}

// gop: a keyframe every two seconds, based on the movie's frame rate (48 frames if unknown).
func gop(fps float64) string {
	if fps <= 0 {
		return "48"
	}
	return strconv.Itoa(int(fps*2 + 0.5))
}

// AudioOut is the audio processing of a conversion.
type AudioOut int

const (
	// AudioAAC: stereo AAC, played by all browsers (default).
	AudioAAC AudioOut = iota
	// AudioCopy: track copied as is (AC3, E-AC3 and Atmos audio: played by Safari and iOS).
	AudioCopy
	// AudioSurround: E-AC3 5.1 (multichannel audio Safari and iOS do not play as is: DTS, TrueHD…).
	AudioSurround
	// AudioAAC51: AAC 5.1, played by all browsers (Chrome, Firefox) when the original audio is multichannel.
	AudioAAC51
	// AudioCopyAAC: AAC track copied as is in every browser, its ADTS framing (TS streams) rewritten
	// for MP4 (aac_adtstoasc refuses any other codec, hence a mode of its own).
	AudioCopyAAC
)

// String names the audio processing (Kinoria-Audio header, player label): aac, copy or surround.
func (a AudioOut) String() string {
	switch a {
	case AudioCopy, AudioCopyAAC:
		return "copy"
	case AudioSurround:
		return "surround"
	case AudioAAC51:
		return "aac51"
	}
	return "aac"
}

// movflags: fragmented MP4 playable as a stream. Copied audio (AC3, E-AC3): header written after the first
// fragment (delay_moov), as ffmpeg has to read the first frames to describe the track.
func (a AudioOut) movflags() string {
	if a == AudioCopy || a == AudioCopyAAC {
		return "frag_keyframe+empty_moov+delay_moov+default_base_moof"
	}
	return "frag_keyframe+empty_moov+default_base_moof"
}

func (a AudioOut) args() []string {
	switch a {
	case AudioCopy:
		return []string{"-c:a", "copy"}
	case AudioCopyAAC:
		return []string{"-c:a", "copy", "-bsf:a", "aac_adtstoasc"}
	case AudioSurround:
		return []string{"-c:a", "eac3", "-ac", "6", "-b:a", "640k"}
	case AudioAAC51:
		return []string{"-c:a", "aac", "-ac", "6", "-b:a", "448k"}
	}
	return []string{"-c:a", "aac", "-ac", "2", "-b:a", "192k"}
}

// audioMap selects the wanted audio track; "?": no error for a file without audio.
func audioMap(audio int) string {
	return "0:a:" + itoa(max(audio, 0)) + "?"
}

// target reduces the resolution to 1080p at most, keeping the aspect ratio and even dimensions.
func (o TranscodeOpts) target() (int, int) {
	w, h := o.Width, o.Height
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	if w > 1920 || h > 1080 {
		if w*1080 > h*1920 {
			w, h = 1920, h*1920/w
		} else {
			w, h = w*1080/h, 1080
		}
	}
	return w &^ 1, h &^ 1
}

// TranscodeArgs builds the hardware transcoding ffmpeg command (VAAPI): HEVC decoding by the GPU,
// conversion to 8-bit SDR, reduction to 1080p at most, H.264 encoding, stereo AAC audio, fragmented MP4.
func TranscodeArgs(input, device string, start float64, o TranscodeOpts) []string {
	args := []string{"-hide_banner", "-loglevel", "info", "-nostats", "-nostdin"}
	if o.SoftwareDecode {
		args = append(args, "-init_hw_device", "vaapi=va:"+device, "-filter_hw_device", "va")
	} else {
		args = append(args, "-hwaccel", "vaapi", "-hwaccel_device", device, "-hwaccel_output_format", "vaapi")
	}
	args = append(args, "-reconnect", "1", "-reconnect_delay_max", "5", "-seekable", seekable(start),
		// No data for a minute (provider silent): ffmpeg gives up, the viewer gets an error and the connection is
		// freed, instead of an endless spinner holding it.
		"-rw_timeout", rwTimeout)
	if start > 0 {
		args = append(args, "-ss", strconv.FormatFloat(start, 'f', 3, 64))
	}
	var filters []string
	if o.SoftwareDecode {
		filters = append(filters, "format=nv12", "hwupload")
	}
	if o.HDR && o.Tonemap {
		filters = append(filters, "tonemap_vaapi=format=nv12:t=bt709:m=bt709:p=bt709")
	}
	scale := "scale_vaapi=format=nv12"
	w, h := o.target()
	if w > 0 && (w != o.Width || h != o.Height) {
		scale = fmt.Sprintf("scale_vaapi=w=%d:h=%d:format=nv12", w, h)
	}
	filters = append(filters, scale)
	rate, peak, buf := rates(h)
	args = append(args,
		"-i", input,
		"-map", "0:v:0", "-map", audioMap(o.Audio),
		"-vf", strings.Join(filters, ","),
		"-c:v", "h264_vaapi", "-profile:v", "high", "-b:v", rate, "-maxrate", peak, "-bufsize", buf, "-g", gop(o.FPS))
	if o.HDR && o.Tonemap {
		// Picture brought to BT.709 by tonemap_vaapi: it is written into the H.264 stream (VUI) by a bitstream filter. The
		// -colorspace / -color_primaries / -color_trc options would make ffmpeg insert a software colour
		// conversion before the encoder, impossible with pictures kept on the GPU ("Function not implemented").
		args = append(args, "-bsf:v", "h264_metadata=colour_primaries=1:transfer_characteristics=1:matrix_coefficients=1")
	}
	args = append(args, o.AudioOut.args()...)
	return append(args,
		"-sn", "-dn", "-map_chapters", "-1", // MKV chapters: in MP4, one more text track
		"-movflags", o.AudioOut.movflags(),
		"-f", "mp4", "pipe:1")
}

// Subs requests text subtitle extraction during a conversion: SID identifies the session (chosen by the
// player), Owner the account and title, the only ones allowed to read its cues. Empty SID: no extraction.
type Subs struct{ SID, Owner string }

// ServeRemux converts the stream on the fly (video copied). ffmpeg stops with the request, which frees the provider connection.
func (p *Player) ServeRemux(w http.ResponseWriter, r *http.Request, src source.Source, t source.Ref, start float64, audio int, out AudioOut, subs Subs) error {
	input, target, done, err := p.relay.registerTarget(src, t, false)
	if err != nil {
		return err
	}
	defer done()
	extra, end := p.beginSubs(t, subs.SID, subs.Owner)
	defer end()
	var onMux func(float64)
	if token := r.URL.Query().Get("seek"); start > 0 && ValidSeekToken(token) {
		onMux = func(dts float64) { p.seeks.set(token, max(start+dts, 0)) }
	}
	_, err = runFFmpegInput(w, r, "remux", start, append(RemuxArgs(input, start, audio, out), extra...), p.remember(t, target.fileSize), nil, onMux)
	return err
}

// remember records the tracks ffmpeg describes when a conversion starts; size gives the file size the relay learnt
// (ffmpeg has read the start of the file when it describes it).
func (p *Player) remember(t source.Ref, size func() int64) func(string) {
	return func(head string) {
		f := parseFile(head)
		if len(f.Tracks) > 0 || f.Duration > 0 {
			p.tracks.set(trackKey(t), f.Tracks, f.Duration)
		}
		if f.VideoCodec != "" {
			p.formats.Store(trackKey(t), f)
			if p.OnFile != nil {
				go p.OnFile(t, f, size())
			}
		}
	}
}

// ServeTranscode transcodes the stream to H.264 with the GPU. If hardware tone mapping fails before the first
// frame, it starts again without it (less accurate colours, but playback possible).
func (p *Player) ServeTranscode(w http.ResponseWriter, r *http.Request, src source.Source, t source.Ref, device string, start float64, o TranscodeOpts, subs Subs) error {
	input, target, done, err := p.relay.registerTarget(src, t, false)
	if err != nil {
		return err
	}
	defer done()
	extra, end := p.beginSubs(t, subs.SID, subs.Owner)
	defer end()
	if f, ok := p.Format(t); ok {
		// Tone mapping decided from the file ffmpeg already described, not from the declared details:
		// an HDR file listed as SDR no longer plays washed out, an SDR one listed as HDR no longer fails tonemap_vaapi.
		o.HDR = f.HDR != ""
	}
	o.Tonemap = p.tonemaps(t, o.HDR)
	wrote, err := runFFmpeg(w, r, "transcode", start, append(TranscodeArgs(input, device, start, o), extra...), p.remember(t, target.fileSize))
	if err != nil && !wrote && o.Tonemap && r.Context().Err() == nil && !errors.Is(err, source.ErrBusy) {
		slog.Warn("transcode: retrying without tone mapping", "err", err)
		o.Tonemap = false
		_, err = runFFmpeg(w, r, "transcode", start, append(TranscodeArgs(input, device, start, o), extra...), p.remember(t, target.fileSize))
		if f, ok := p.Format(t); err == nil && (!ok || f.HDR != "") {
			p.noTonemap.Store(trackKey(t), true) // HDR passed without conversion: washed-out colours, reported to the player
		}
	}
	return err
}

// Format returns the video ffmpeg described during a previous conversion of this file (resolution, HDR, field
// order), if any.
func (p *Player) Format(t source.Ref) (FileInfo, bool) {
	v, ok := p.formats.Load(trackKey(t))
	if !ok {
		return FileInfo{}, false
	}
	return v.(FileInfo), true
}

// legacyVideo: video codecs no browser plays (ffmpeg name → displayed name). Converted to H.264 by the GPU, decoded
// by ffmpeg itself (TranscodeOpts.SoftwareDecode); copied as is, they gave a black picture.
var legacyVideo = map[string]string{
	"mpeg1video": "MPEG-1", "mpeg2video": "MPEG-2", "vc1": "VC-1", "wmv3": "WMV", "mpeg4": "MPEG-4 Part 2",
	"msmpeg4v3": "MPEG-4 Part 2", "msmpeg4v2": "MPEG-4 Part 2",
}

// LegacyVideo returns the displayed name of a video codec no browser plays, "" for the others.
func LegacyVideo(codec string) string { return legacyVideo[codec] }

// TonemapFailed tells that the GPU could not convert this file's HDR to SDR during a previous
// conversion: the transcoded picture plays with washed-out colours.
func (p *Player) TonemapFailed(t source.Ref) bool {
	_, ok := p.noTonemap.Load(trackKey(t))
	return ok
}

// runFFmpeg starts ffmpeg and sends its output to the browser. wrote tells whether bytes were already sent
// (after which a retry is no longer possible).
func runFFmpeg(w http.ResponseWriter, r *http.Request, label string, start float64, args []string, onHead func(string)) (wrote bool, err error) {
	return runFFmpegInput(w, r, label, start, args, onHead, nil, nil)
}

// runFFmpegInput: like runFFmpeg, with an input read by ffmpeg on pipe:0 (shared live TV).
// onMux, if set, receives the decoding time of the first muxed packets (RemuxArgs with -debug_ts, see seekstart.go).
func runFFmpegInput(w http.ResponseWriter, r *http.Request, label string, start float64, args []string, onHead func(string), stdin io.Reader, onMux func(float64)) (wrote bool, err error) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return false, ErrNoFFmpeg
	}
	// Arguments built by Kinoria (RemuxArgs, TranscodeArgs), no shell; the input is the local relay address.
	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	cmd := exec.CommandContext(ctx, bin, args...) // #nosec G204 -- ffmpeg found in PATH, internal arguments
	stderr := &stderrCapture{onHead: onHead, mux: muxStart{report: onMux}}
	cmd.Stderr = stderr
	cmd.Stdin = stdin
	// End of ffmpeg: do not wait forever for the input copy (live stream stuck at the provider).
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return false, err
	}
	if err := cmd.Start(); err != nil {
		return false, err
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store")
	began := time.Now()
	fw := &flushWriter{w: w, rc: http.NewResponseController(w)}
	fw.first = func() {
		slog.Info(label+" started", "start", start, "wait", time.Since(began).Round(100*time.Millisecond))
	}
	n, copyErr := io.Copy(fw, out)
	if copyErr != nil {
		// The output takes nothing more (HLS segmenting stopped, viewer gone): ffmpeg would wait forever to write the
		// rest, holding the provider's connection.
		stop()
	}
	waitErr := cmd.Wait()
	stderr.mux.flush()
	slog.Info(label+" finished", "start", start, "duration", time.Since(began).Round(time.Second), "bytes", n)
	if r.Context().Err() != nil {
		return n > 0, nil
	}
	if copyErr != nil {
		return true, copyErr // nothing to try again: there is nobody to send it to
	}
	if waitErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if busyReply.MatchString(msg) {
			return n > 0, source.ErrBusy
		}
		slog.Warn("ffmpeg", "step", label, "err", waitErr, "stderr", msg, "gpu", strings.Join(stderr.gpu, " | "))
		reason := ffmpegReason(msg)
		if len(stderr.gpu) > 0 {
			// The cause of a GPU fallback to software decoding is higher up in the output: it goes first.
			reason = strings.Join(stderr.gpu, " · ") + " · " + reason
		}
		return n > 0, &FFmpegError{Err: waitErr, Reason: reason}
	}
	return n > 0, nil
}

// busyReply recognises a refusal from the local relay (saturated provider) in ffmpeg's output: "HTTP error 503",
// "Server returned 429 …". Not a plain "503": it also appears in memory addresses and sizes.
var busyReply = regexp.MustCompile(`(?i)(HTTP error|Server returned) (429|503)\b`)

// FFmpegError: ffmpeg stopped with an error. Reason sums up its cause (last error lines), shown to
// administrators instead of "internal error".
type FFmpegError struct {
	Err    error
	Reason string
}

func (e *FFmpegError) Error() string { return "conversion interrompue : " + e.Err.Error() }
func (e *FFmpegError) Unwrap() error { return e.Err }

// ffmpegReason keeps, from ffmpeg's error output, the first three lines that say why (error, failure,
// missing function), without format lists, generic closing lines or the relay address.
func ffmpegReason(stderr string) string {
	var keep []string
	for _, l := range strings.Split(stderr, "\n") {
		l = strings.TrimSpace(l)
		low := strings.ToLower(l)
		if l == "" || len(l) >= 200 || strings.Contains(l, "http://") || strings.Contains(low, "terminating thread") || strings.Contains(low, "conversion failed") {
			continue
		}
		if strings.Contains(low, "error") || strings.Contains(low, "failed") || strings.Contains(low, "not implemented") || strings.Contains(low, "invalid") {
			// Without ffmpeg's memory address ("[vf#0:0 @ 0x7f31…]"): unreadable and changing.
			if i := strings.Index(l, "] "); strings.HasPrefix(l, "[") && i > 0 {
				l = l[i+2:]
			}
			keep = append(keep, l)
		}
		if len(keep) == 3 {
			break
		}
	}
	return strings.Join(keep, " · ")
}

type flushWriter struct {
	w     io.Writer
	rc    *http.ResponseController
	first func() // called on the first write (startup delay log)
}

func (f *flushWriter) Write(p []byte) (int, error) {
	if f.first != nil {
		f.first()
		f.first = nil
	}
	n, err := f.w.Write(p)
	_ = f.rc.Flush()
	return n, err
}

// seekable: at the start of the movie, sequential read (ffmpeg does not go looking for the index at the end of the
// MKV file, startup is faster); to resume mid-movie, direct seeks through partial requests (Range).
func seekable(start float64) string {
	if start > 0 {
		return "1"
	}
	return "0"
}
