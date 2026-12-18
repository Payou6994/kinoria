package catalog

import (
	"strings"

	"kinoria/internal/source"
)

// Verdict is what a checked technical sheet says about a version, against what its name promises.
type Verdict struct {
	Fake4K     bool // 2160p frame, but a bitrate below what real 4K needs
	NoHDR      bool // HDR announced (name or provider), none in the file
	LowBitrate bool // measured bitrate under the threshold of its resolution and codec
	Real4K     bool // 2160p frame, not flagged as fake
	RealHDR    bool // HDR seen in the file
}

// is2160 and is1080 reuse the frame tests of StreamQuality, so a cropped scope frame still counts.
func is2160(tc source.Tech) bool { return tc.Width >= 3200 || tc.Height >= 1800 }
func is1080(tc source.Tech) bool { return tc.Width >= 1800 || tc.Height >= 1000 }

// LowBitrate reports whether kbps is under the floor for that resolution and codec. An unknown bitrate (0) and
// resolutions under 1080p never give a verdict: the thresholds would only be guesses there.
func LowBitrate(height int, codec string, kbps int) bool {
	if kbps <= 0 {
		return false
	}
	modern := false
	switch strings.ToLower(codec) {
	case "hevc", "h265", "av1":
		modern = true
	}
	switch {
	case height >= 1800:
		if modern {
			return kbps < 8000
		}
		return kbps < 12000
	case height >= 1000:
		if modern {
			return kbps < 2500
		}
		return kbps < 4000
	}
	return false
}

// NamedDV reports whether the upper-cased name and category promise Dolby Vision.
func NamedDV(named string) bool {
	return strings.Contains(named, "DOLBY VISION") || strings.Contains(named, " DV ") || strings.Contains(named, "DOVI")
}

// NamedHDR reports whether the upper-cased name and category promise any HDR (Dolby Vision included).
func NamedHDR(named string) bool {
	return NamedDV(named) || strings.Contains(named, "HDR")
}

// Judge gives the verdict of a checked sheet; named is the upper-cased name and category. Without a probe
// (Checked == 0) the sheet is only what the provider declared, so there is no verdict.
func Judge(tc source.Tech, named string) Verdict {
	if tc.Checked == 0 {
		return Verdict{}
	}
	var v Verdict
	// Normalised heights: LowBitrate keys on height only, and a 3840x1600 scope frame is still 2160p here.
	switch {
	case is2160(tc):
		v.LowBitrate = LowBitrate(2160, tc.VideoCodec, tc.MeasuredBitrate)
		v.Fake4K = v.LowBitrate
		v.Real4K = !v.Fake4K
	case is1080(tc):
		v.LowBitrate = LowBitrate(1080, tc.VideoCodec, tc.MeasuredBitrate)
	}
	// A Dolby Vision profile 5 file has no PQ transfer but does carry the DOVI record: that is HDR, not its absence.
	hasHDR := tc.HDR != "" || tc.DVProfile > 0
	v.RealHDR = hasHDR
	v.NoHDR = !hasHDR && (tc.ClaimedHDR != "" || NamedHDR(named))
	return v
}
