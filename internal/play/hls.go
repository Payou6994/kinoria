package play

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math/bits"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// HLS: Safari (iPhone, iPad, Mac) and the iOS app do not play an MP4 sent as a stream without partial
// requests (conversions, live TV). For them, the fragmented MP4 produced by Kinoria is cut into HLS segments
// of a few seconds, without re-encoding (plain copy), in a temporary folder served by the API.

// Playlists of an HLS session: HLSPlaylist is the address given to the player. For an HEVC video, it is a master
// playlist (HLSMaster, written by Segment) that announces the codec and dynamic range and points to the segment
// playlist (HLSMedia, written by ffmpeg); without it, iOS rejects HDR video. Otherwise, HLSPlaylist serves HLSMedia directly.
const (
	HLSPlaylist = "index.m3u8"
	HLSMedia    = "media.m3u8"
	HLSMaster   = "master.m3u8"
)

// HLSArgs builds the ffmpeg command that cuts the fragmented MP4 read from standard input into HLS segments (fMP4),
// run in the session folder: relative names (ffmpeg writes the initialisation segment in its current folder).
// live: sliding window of a few segments (live TV). Otherwise, full playlist (EVENT type) and input read at
// the video's pace after a one-minute lead: the provider is not drained at full speed and the
// temporary folder grows at the movie's pace, segments already watched being deleted as playback goes on.
func HLSArgs(live bool, videoTag string) []string {
	args := []string{"-hide_banner", "-loglevel", "warning", "-nostats", "-nostdin"}
	if !live {
		args = append(args, "-readrate", "1.25", "-readrate_initial_burst", "60")
	}
	args = append(args,
		"-i", "pipe:0",
		// Video and audio only: a text track (chapters of the original file) would make segmenting fail.
		"-map", "0:v:0", "-map", "0:a?", "-map_chapters", "-1", "-c", "copy")
	if videoTag != "" {
		args = append(args, "-tag:v", videoTag)
	}
	args = append(args,
		"-strict", "unofficial", // keeps the Dolby Vision description (dvcC, dvvC), dropped by default
		"-f", "hls", "-hls_time", "4", "-hls_segment_type", "fmp4",
		"-hls_fmp4_init_filename", "init.mp4",
		"-hls_segment_filename", "seg%05d.m4s")
	if live {
		args = append(args, "-hls_list_size", "6", "-hls_flags", "delete_segments+omit_endlist+independent_segments")
	} else {
		args = append(args, "-hls_list_size", "0", "-hls_playlist_type", "event", "-hls_flags", "independent_segments")
	}
	return append(args, HLSMedia)
}

// Segment cuts in into HLS segments in dir until the end of the stream or the cancellation of ctx.
// bitrate gives the file's bitrate in bit/s (0: unknown), read once the first bytes have arrived.
func Segment(ctx context.Context, in io.Reader, dir string, live bool, bitrate func() int) error {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return ErrNoFFmpeg
	}
	// Header of the fragmented MP4 (track description, at the very start): video tag to fix for Apple.
	br := bufio.NewReaderSize(in, hlsPeek)
	head, _ := br.Peek(hlsPeek)
	bw := 0
	if bitrate != nil {
		bw = bitrate()
	}
	if master := hlsMaster(head, bw); master != "" {
		if err := os.WriteFile(filepath.Join(dir, HLSMaster), []byte(master), 0o600); err != nil {
			return err
		}
	}
	cmd := exec.CommandContext(ctx, bin, HLSArgs(live, appleVideoTag(head))...) // #nosec G204 -- ffmpeg found in PATH, internal arguments
	cmd.Dir = dir
	cmd.Stdin = br
	stderr := &stderrCapture{}
	cmd.Stderr = stderr
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil && ctx.Err() == nil {
		return fmt.Errorf("découpage HLS : %w %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// hlsPeek: bytes read ahead to find the track description (a few KB at the head of the fragmented MP4).
const hlsPeek = 256 << 10

// appleVideoTag returns the video tag Apple expects when ffmpeg wrote another one. An HEVC video
// copied from an MKV is tagged "hev1" ("dvhe" in Dolby Vision): Safari and iOS only play "hvc1" ("dvh1").
// head: start of the stream, where the track description is; empty if nothing to fix.
func appleVideoTag(head []byte) string {
	// Only the track description, before the first fragment: no false positive in the pictures.
	head = trackHeader(head)
	switch {
	case dvProfile(head) == 5:
		// Dolby Vision profile 5 only exists as Dolby Vision, whatever name ffmpeg copied it under (often hev1).
		return "dvh1"
	case bytes.Contains(head, []byte("dvhe")), bytes.Contains(head, []byte("hev1")):
		// Dolby Vision profiles 7 and 8 carry an HDR10 base layer, played everywhere as "hvc1" (iOS does not
		// always play profile 8 as Dolby Vision).
		return "hvc1"
	}
	return ""
}

// dvProfile returns the Dolby Vision profile (dvcC or dvvC box), 0 without Dolby Vision.
func dvProfile(head []byte) int {
	if c := dvConfig(head); c != nil {
		return int(c[2]>>1) & 0x7f
	}
	return 0
}

// dvConfig returns the Dolby Vision configuration (content of dvcC or dvvC, at least 5 bytes), nil without Dolby Vision.
func dvConfig(head []byte) []byte {
	for _, typ := range []string{"dvcC", "dvvC"} {
		if c := box(head, typ); len(c) >= 5 {
			return c
		}
	}
	return nil
}

// dvLevel: Dolby Vision level of the configuration.
func dvLevel(c []byte) int {
	return int((c[2]&1)<<5 | c[3]>>3)
}

// trackHeader returns the track description: the start of the stream, before the first fragment.
func trackHeader(head []byte) []byte {
	if i := bytes.Index(head, []byte("moof")); i >= 0 {
		return head[:i]
	}
	return head
}

// box returns the content of the first MP4 box of this type (without its 8-byte header), nil if absent.
func box(data []byte, typ string) []byte {
	i := bytes.Index(data, []byte(typ))
	if i < 4 {
		return nil
	}
	size := int(binary.BigEndian.Uint32(data[i-4 : i]))
	if size < 8 || i-4+size > len(data) {
		return nil
	}
	return data[i+4 : i-4+size]
}

// hlsMaster builds the master playlist of an HEVC video (Dolby Vision included): exact codec (RFC 6381) and dynamic
// range (PQ, HLG or SDR) read from the track description. Empty for another video (H.264: not needed).
func hlsMaster(head []byte, bandwidth int) string {
	head = trackHeader(head)
	audio := audioCodec(head)
	codec := hevcCodec(box(head, "hvcC"))
	if codec == "" {
		// H.264: master playlist only to announce audio other than AAC (copied AC3, E-AC3).
		a := box(head, "avcC")
		if len(a) < 4 || audio == "" || audio == "mp4a.40.2" {
			return ""
		}
		codec = fmt.Sprintf("avc1.%02X%02X%02X", a[1], a[2], a[3])
	}
	tag := appleVideoTag(head)
	dv := dvConfig(head)
	supplemental := ""
	switch {
	case tag == "dvh1" && dv != nil:
		codec = fmt.Sprintf("dvh1.%02d.%02d", dvProfile(head), dvLevel(dv))
	case dv != nil && dvProfile(head) == 8:
		// Dolby Vision 8.1 (HDR10 base) or 8.4 (HLG base): base layer as hvc1, Dolby Vision announced as well for
		// devices that play it (the others ignore it and keep HDR10 or HLG).
		switch compat := dv[4] >> 4; compat {
		case 1:
			supplemental = fmt.Sprintf(",SUPPLEMENTAL-CODECS=\"dvh1.08.%02d/db1p\"", dvLevel(dv))
		case 4:
			supplemental = fmt.Sprintf(",SUPPLEMENTAL-CODECS=\"dvh1.08.%02d/db4h\"", dvLevel(dv))
		}
	}
	codecs := codec
	if audio != "" {
		codecs += "," + audio
	}
	vrange := "SDR"
	if c := box(head, "colr"); len(c) >= 8 && string(c[:4]) == "nclx" {
		switch binary.BigEndian.Uint16(c[6:8]) { // transfer characteristics
		case 16:
			vrange = "PQ"
		case 18:
			vrange = "HLG"
		}
	}
	if tag == "dvh1" {
		vrange = "PQ" // Dolby Vision 5: often without "colr", yet it is PQ
	}
	// Resolution (without it, iOS discards 4K) and bitrate: the file's (+10 % for the container) if known,
	// otherwise a plausible bitrate for this resolution.
	w, h := videoSize(head)
	rate, res := 8000000, ""
	if w > 0 && h > 0 {
		res = fmt.Sprintf(",RESOLUTION=%dx%d", w, h)
		switch {
		case h >= 1600 || w >= 3000:
			rate = 20000000
		case h <= 800:
			rate = 4000000
		}
	}
	if bandwidth > 0 {
		rate = bandwidth + bandwidth/10
	}
	return fmt.Sprintf("#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-INDEPENDENT-SEGMENTS\n"+
		"#EXT-X-STREAM-INF:BANDWIDTH=%d,CODECS=\"%s\"%s%s,VIDEO-RANGE=%s\n%s\n", rate, codecs, supplemental, res, vrange, HLSMedia)
}

// videoSize reads the width and height from the video track description (hvc1, hev1, dvh1, dvhe, avc1 entry).
func videoSize(head []byte) (int, int) {
	for _, typ := range []string{"hvc1", "hev1", "dvh1", "dvhe", "avc1", "avc3"} {
		if e := box(head, typ); len(e) >= 28 {
			return int(binary.BigEndian.Uint16(e[24:26])), int(binary.BigEndian.Uint16(e[26:28]))
		}
	}
	return 0, 0
}

// audioCodec returns the name (RFC 6381) of the audio described in the header: AC3, E-AC3 (copied for Apple) or AAC-LC.
func audioCodec(head []byte) string {
	switch {
	case bytes.Contains(head, []byte("ec-3")):
		return "ec-3"
	case bytes.Contains(head, []byte("ac-3")):
		return "ac-3"
	case bytes.Contains(head, []byte("mp4a")):
		return "mp4a.40.2"
	}
	return ""
}

// hevcCodec translates the HEVC configuration record (hvcC box) into an RFC 6381 codec name, for example
// "hvc1.2.4.L153.B0" (Main 10, level 5.1). Empty if the box is missing or too short.
func hevcCodec(c []byte) string {
	if len(c) < 13 {
		return ""
	}
	space, tier, profile := c[1]>>6, (c[1]>>5)&1, c[1]&0x1f
	compat := bits.Reverse32(binary.BigEndian.Uint32(c[2:6]))
	var b strings.Builder
	b.WriteString("hvc1.")
	if space > 0 {
		b.WriteByte('A' + space - 1)
	}
	fmt.Fprintf(&b, "%d.%X.", profile, compat)
	if tier == 1 {
		b.WriteByte('H')
	} else {
		b.WriteByte('L')
	}
	fmt.Fprintf(&b, "%d", c[12])
	constraints := c[6:12]
	for len(constraints) > 0 && constraints[len(constraints)-1] == 0 {
		constraints = constraints[:len(constraints)-1]
	}
	for _, x := range constraints {
		fmt.Fprintf(&b, ".%X", x)
	}
	return b.String()
}

// HLSFile tells whether name is a file an HLS session may serve (playlist, initialisation segment, segments).
func HLSFile(name string) bool {
	if name == HLSPlaylist || name == HLSMedia || name == "init.mp4" {
		return true
	}
	_, ok := HLSSegment(name)
	return ok
}

// HLSSegment returns the number of a segment (seg00042.m4s → 42).
func HLSSegment(name string) (int, bool) {
	if len(name) != len("seg00000.m4s") || !strings.HasPrefix(name, "seg") || !strings.HasSuffix(name, ".m4s") {
		return 0, false
	}
	n := 0
	for _, c := range name[3:8] {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}
