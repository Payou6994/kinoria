package catalog

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Nettoyage des noms pour les sources que Kinoria regroupe lui-même (Xtream). Leçons tirées d'autres projets :
// barres verticales Unicode (│┃｜) utilisées comme séparateurs, étiquettes de qualité dans le nom, et prudence :
// un titre court (« 65 », « AKA », « IF ») ne doit jamais être vidé par le nettoyage.

var pipes = strings.NewReplacer("│", "|", "┃", "|", "｜", "|", "¦", "|")

// qualityTag reconnaît une étiquette de qualité ou de langue, seule ou entre crochets/parenthèses.
var qualityTag = regexp.MustCompile(`(?i)[\[(]?\b(4K|UHD|2160P|1080P|720P|480P|FHD|FULL ?HD|HD|SD|HDR10\+?|HDR|DOLBY ?VISION|DV|DOVI|HEVC|X265|H265|X264|H264|VOSTFR|VOST|MULTI|VFF|VFQ|VFI|VF|VO|TRUEFRENCH|SUBFRENCH)\b[\])]?`)

// StripTags retire du nom les étiquettes de qualité ou de langue (« Hurlevent 4K », « Film [VOSTFR] ») et les renvoie.
// Si le reste ne contient plus de lettre ni de chiffre, le nom est gardé tel quel.
func StripTags(name string) (string, []string) {
	var tags []string
	out := qualityTag.ReplaceAllStringFunc(name, func(m string) string {
		tags = append(tags, strings.ToUpper(strings.Trim(m, "[]() ")))
		return " "
	})
	out = strings.Join(strings.Fields(out), " ")
	out = strings.Trim(out, " -–—|:")
	out = strings.TrimSpace(strings.ReplaceAll(out, "()", ""))
	out = strings.TrimSpace(strings.ReplaceAll(out, "[]", ""))
	if !hasWord(out) {
		return strings.TrimSpace(name), nil
	}
	return out, tags
}

func hasWord(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

// DisplayName nettoie un nom brut de fournisseur pour l'affichage : préfixe (« FR | »), année finale, étiquettes.
func DisplayName(raw string, year int) (string, []string) {
	n := CleanName(pipes.Replace(raw), year)
	return StripTags(n)
}

// IdentKey renvoie la clé de regroupement d'un titre : l'identifiant TMDb déclaré par la source, sinon IMDb, sinon le
// nom normalisé et l'année. Jamais d'identifiant deviné par une recherche : un mauvais regroupement ne se défait pas.
func IdentKey(tmdb, imdb, name string, year int) string {
	if t := strings.TrimSpace(tmdb); t != "" && t != "0" {
		return "tmdb:" + t
	}
	if i := strings.ToLower(strings.TrimSpace(imdb)); strings.HasPrefix(i, "tt") {
		return "imdb:" + i
	}
	n := normalize(name)
	if n == "" {
		return ""
	}
	if year > 0 {
		return "name:" + n + ":" + itoa(year)
	}
	return "name:" + n
}

var accents = strings.NewReplacer(
	"à", "a", "â", "a", "ä", "a", "á", "a", "ã", "a", "å", "a", "ç", "c", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"î", "i", "ï", "i", "í", "i", "ì", "i", "ô", "o", "ö", "o", "ó", "o", "ò", "o", "õ", "o", "ù", "u", "û", "u",
	"ü", "u", "ú", "u", "ÿ", "y", "ñ", "n", "œ", "oe", "æ", "ae", "ß", "ss",
)

// normalize réduit un nom à ses lettres et chiffres, en minuscules et sans accents, pour comparer deux publications du
// même titre (« Spider-Man », « Spider Man » et « SPIDER MAN » donnent la même clé).
func normalize(s string) string {
	s = accents.Replace(strings.ToLower(s))
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for n > 0 {
		d = append([]byte{byte('0' + n%10)}, d...)
		n /= 10
	}
	return string(d)
}

// YearFromName lit une année plausible écrite en fin de nom, entre parenthèses ou crochets (« Film (2016) », « Film [2016] 4K »).
func YearFromName(raw string) int {
	n, _ := StripTags(pipes.Replace(raw))
	if m := trailingYear.FindStringSubmatch(n); m != nil {
		if y, err := strconv.Atoi(m[1]); err == nil && y >= 1890 && y <= 2100 {
			return y
		}
	}
	return 0
}
