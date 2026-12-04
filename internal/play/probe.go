package play

import (
	"regexp"
	"strconv"
	"strings"
)

// FileInfo is what ffmpeg describes of the file when a conversion starts: the actual video (resolution, HDR,
// Dolby Vision), the tracks and the duration. It is used to correct the technical details declared by the source (see
// Player.OnFile), often missing or wrong.
type FileInfo struct {
	VideoCodec string
	Width      int
	Height     int
	HDR        string // "Dolby Vision", "HDR10", "HLG" or empty (SDR)
	DVProfile  int    // Dolby Vision profile (5, 7, 8…), 0 without Dolby Vision or if unknown
	Interlaced bool   // interlaced picture (field order "top first", "bottom first"): broadcast TV
	Duration   int    // seconds
	Tracks     []Track
}

var (
	videoStream = regexp.MustCompile(`^\s*Stream #0:\d+(?:\[[^\]]*\])?(?:\([a-zA-Z]{2,3}\))?(?:\[[^\]]*\])?: Video: ([^,\s]+)(.*)$`)
	videoDims   = regexp.MustCompile(`, (\d{3,5})x(\d{3,5})`)
	dvProfileRe = regexp.MustCompile(`profile: (\d+)`)
)

// parseFile reads ffmpeg's description of the inputs ("info" level): first video that is not a cover art,
// its side data ("DOVI configuration record"), the tracks and the duration.
func parseFile(stderr string) FileInfo {
	f := FileInfo{Tracks: parseTracks(stderr), Duration: parseDuration(stderr)}
	if i := strings.Index(stderr, "Output #"); i >= 0 {
		stderr = stderr[:i]
	}
	inVideo := false
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimRight(line, "\r")
		if m := videoStream.FindStringSubmatch(line); m != nil && f.VideoCodec == "" && !strings.Contains(m[2], "attached pic") {
			f.VideoCodec, inVideo = m[1], true
			if s := videoDims.FindStringSubmatch(m[2]); s != nil {
				f.Width, _ = strconv.Atoi(s[1])
				f.Height, _ = strconv.Atoi(s[2])
			}
			f.Interlaced = strings.Contains(m[2], "top first") || strings.Contains(m[2], "bottom first") ||
				strings.Contains(m[2], "top coded first") || strings.Contains(m[2], "bottom coded first")
			switch {
			case strings.Contains(m[2], "smpte2084"):
				f.HDR = "HDR10"
			case strings.Contains(m[2], "arib-std-b67"):
				f.HDR = "HLG"
			}
			continue
		}
		if strings.Contains(line, "Stream #") {
			inVideo = false
			continue
		}
		if inVideo && strings.Contains(line, "DOVI configuration record") {
			f.HDR = "Dolby Vision"
			if m := dvProfileRe.FindStringSubmatch(line); m != nil {
				f.DVProfile, _ = strconv.Atoi(m[1])
			}
		}
	}
	return f
}

// Channels converts a channel layout described by ffmpeg ("5.1(side)", "stereo", "6 channels") into a
// number of channels (0 if unknown).
func Channels(layout string) int {
	switch {
	case layout == "mono":
		return 1
	case layout == "stereo":
		return 2
	case strings.HasPrefix(layout, "5.1"):
		return 6
	case strings.HasPrefix(layout, "7.1"):
		return 8
	}
	if n, _, ok := strings.Cut(layout, " channels"); ok {
		v, _ := strconv.Atoi(n)
		return v
	}
	return 0
}
