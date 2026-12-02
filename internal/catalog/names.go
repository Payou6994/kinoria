package catalog

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Name cleanup for the sources Kinoria groups itself (Xtream). Lessons learned from other projects:
// Unicode vertical bars (│┃｜) used as separators, quality labels in the name, and caution:
// a short title ("65", "AKA", "IF") must never be emptied by the cleanup.

var pipes = strings.NewReplacer("│", "|", "┃", "|", "｜", "|", "¦", "|")

// qualityTag recognizes a quality or language label, alone or in brackets/parentheses.
var qualityTag = regexp.MustCompile(`(?i)[\[(]?\b(4K|UHD|2160P|1080P|720P|480P|FHD|FULL ?HD|HD|SD|HDR10\+?|HDR|DOLBY ?VISION|DV|DOVI|HEVC|X265|H265|X264|H264|VOSTFR|VOST|MULTI|VFF|VFQ|VFI|VF|VO|TRUEFRENCH|SUBFRENCH)\b[\])]?`)

// StripTags removes quality or language labels from the name ("Hurlevent 4K", "Film [VOSTFR]") and returns them.
// If the rest no longer contains a letter or digit, the name is kept as is.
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

// DisplayName cleans a raw provider name for display: prefix ("FR | "), trailing year, labels.
func DisplayName(raw string, year int) (string, []string) {
	n := CleanName(pipes.Replace(raw), year)
	return StripTags(n)
}

// IdentKey returns a title's grouping key: the TMDb ID declared by the source, otherwise IMDb, otherwise the
// normalized name and year. Never an ID guessed by a search: a wrong grouping cannot be undone.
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

// normalize reduces a name to its letters and digits, lowercase and without accents, to compare two publications of
// the same title ("Spider-Man", "Spider Man" and "SPIDER MAN" give the same key).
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

// YearFromName reads a plausible year written at the end of a name, in parentheses or brackets ("Film (2016)", "Film [2016] 4K").
func YearFromName(raw string) int {
	n, _ := StripTags(pipes.Replace(raw))
	if m := trailingYear.FindStringSubmatch(n); m != nil {
		if y, err := strconv.Atoi(m[1]); err == nil && y >= 1890 && y <= 2100 {
			return y
		}
	}
	return 0
}
