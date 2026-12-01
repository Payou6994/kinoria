package play

import (
	"regexp"
	"strconv"
	"strings"
)

// FileInfo est ce que ffmpeg décrit du fichier au démarrage d'une conversion : la vidéo réelle (définition, HDR,
// Dolby Vision), les pistes et la durée. Elle sert à corriger la fiche technique déclarée par la source (voir
// Player.OnFile), souvent absente ou fausse.
type FileInfo struct {
	VideoCodec string
	Width      int
	Height     int
	HDR        string // « Dolby Vision », « HDR10 », « HLG » ou vide (SDR)
	Duration   int    // secondes
	Tracks     []Track
}

var (
	videoStream = regexp.MustCompile(`^\s*Stream #0:\d+(?:\[[^\]]*\])?(?:\([a-zA-Z]{2,3}\))?(?:\[[^\]]*\])?: Video: ([^,\s]+)(.*)$`)
	videoDims   = regexp.MustCompile(`, (\d{3,5})x(\d{3,5})`)
)

// parseFile lit la description des entrées de ffmpeg (niveau « info ») : première vidéo qui n'est pas une jaquette,
// ses données annexes (« DOVI configuration record »), les pistes et la durée.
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
		}
	}
	return f
}

// Channels convertit une disposition de canaux décrite par ffmpeg (« 5.1(side) », « stereo », « 6 channels ») en
// nombre de canaux (0 si inconnue).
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
