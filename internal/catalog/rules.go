package catalog

import (
	"fmt"
	"regexp"
	"strings"
)

// Rule ajoute une étiquette (VOSTFR, MULTI…) aux versions dont la catégorie ou le nom correspond au motif.
type Rule struct {
	Pattern *regexp.Regexp
	Label   string
}

// ParseRules lit des règles « motif=ÉTIQUETTE », une par ligne (motif : expression régulière, sans tenir compte de la
// casse). Les lignes vides et celles qui commencent par # sont ignorées.
func ParseRules(text string) ([]Rule, error) {
	var out []Rule
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		pat, label, ok := strings.Cut(line, "=")
		pat, label = strings.TrimSpace(pat), strings.TrimSpace(label)
		if !ok || pat == "" || label == "" {
			return nil, fmt.Errorf("règle %d : « motif=ÉTIQUETTE » attendu", i+1)
		}
		re, err := regexp.Compile("(?i)" + pat)
		if err != nil {
			return nil, fmt.Errorf("règle %d : motif invalide (%v)", i+1, err)
		}
		out = append(out, Rule{Pattern: re, Label: label})
	}
	return out, nil
}

// Labels renvoie les étiquettes des règles qui correspondent au texte, sans doublon, dans l'ordre des règles.
func Labels(rules []Rule, text string) []string {
	var out []string
	for _, r := range rules {
		if r.Pattern.MatchString(text) && !contains(out, r.Label) {
			out = append(out, r.Label)
		}
	}
	return out
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
