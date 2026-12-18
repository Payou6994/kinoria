package catalog

import (
	"encoding/json"
	"strings"

	"kinoria/internal/source"
)

// Detectable qualities of a title, for the catalog badges and the filter of the Movies and Series pages.
// They are deduced from the categories and names of the publications, and from their technical sheet when known:
// no call to the provider.
const (
	Quality4K    = "4k"
	QualityHDR   = "hdr"
	QualityDV    = "dv"
	QualityAtmos = "atmos"
)

// Qualities: all qualities, in display order.
var Qualities = []string{Quality4K, QualityDV, QualityHDR, QualityAtmos}

// StreamQuality deduces the qualities of a publication: name and category at the provider, technical sheet (JSON
// of source.Tech, empty if unknown). Dolby Vision also counts as HDR.
func StreamQuality(name, category, tech string) []string {
	text := " " + strings.ToUpper(category+" "+name) + " "
	var tc source.Tech
	parsed := tech != "" && json.Unmarshal([]byte(tech), &tc) == nil
	if parsed {
		tc = tc.Clean()
	}
	// A checked sheet comes from the file: the name's 4K / HDR / DV words are only promises then.
	checked := tc.Checked != 0
	has := map[string]bool{}
	if !checked {
		if containsAny(text, "4K", "UHD", "2160") {
			has[Quality4K] = true
		}
		if NamedDV(text) {
			has[QualityDV] = true
		}
		if strings.Contains(text, "HDR") {
			has[QualityHDR] = true
		}
	}
	if strings.Contains(text, "ATMOS") {
		has[QualityAtmos] = true
	}
	if parsed {
		if (tc.Width >= 3200 || tc.Height >= 1800) && !Judge(tc, text).Fake4K {
			has[Quality4K] = true
		}
		switch tc.HDR {
		case "":
		case "Dolby Vision":
			has[QualityDV] = true
		default:
			has[QualityHDR] = true
		}
		atmos := strings.Contains(strings.ToLower(tc.AudioProfile), "atmos")
		for _, a := range tc.Audio {
			atmos = atmos || strings.Contains(strings.ToLower(a.Profile), "atmos")
		}
		if atmos {
			has[QualityAtmos] = true
		}
	}
	if has[QualityDV] {
		has[QualityHDR] = true
	}
	var out []string
	for _, q := range Qualities {
		if has[q] {
			out = append(out, q)
		}
	}
	return out
}

func containsAny(s string, words ...string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}
