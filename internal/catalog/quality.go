package catalog

import (
	"encoding/json"
	"strings"

	"kinoria/internal/source"
)

// Qualités repérables d'un titre, pour les pastilles du catalogue et le filtre des pages Films et Séries.
// Elles se déduisent des catégories et des noms des publications, et de leur fiche technique quand elle est connue :
// aucun appel au fournisseur.
const (
	Quality4K    = "4k"
	QualityHDR   = "hdr"
	QualityDV    = "dv"
	QualityAtmos = "atmos"
)

// Qualities : toutes les qualités, dans l'ordre d'affichage.
var Qualities = []string{Quality4K, QualityDV, QualityHDR, QualityAtmos}

// StreamQuality déduit les qualités d'une publication : nom et catégorie chez le fournisseur, fiche technique (JSON
// de source.Tech, vide si inconnue). Le Dolby Vision compte aussi comme HDR.
func StreamQuality(name, category, tech string) []string {
	text := " " + strings.ToUpper(category+" "+name) + " "
	has := map[string]bool{}
	if containsAny(text, "4K", "UHD", "2160") {
		has[Quality4K] = true
	}
	if containsAny(text, "DOLBY VISION", " DV ", "DOVI") {
		has[QualityDV] = true
	}
	if strings.Contains(text, "HDR") {
		has[QualityHDR] = true
	}
	if strings.Contains(text, "ATMOS") {
		has[QualityAtmos] = true
	}
	var tc source.Tech
	if tech != "" && json.Unmarshal([]byte(tech), &tc) == nil {
		tc = tc.Clean()
		if tc.Width >= 3200 || tc.Height >= 1800 {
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
