package catalog

import (
	"fmt"
	"regexp"
	"strings"
)

// Rule adds a label (VOSTFR, MULTI…) to versions whose category or name matches the pattern.
type Rule struct {
	Pattern *regexp.Regexp
	Label   string
}

// ParseRules reads "pattern=LABEL" rules, one per line (pattern: case-insensitive regular expression).
// Empty lines and those starting with # are ignored.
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

// Labels returns the labels of the rules matching the text, without duplicates, in rule order.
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
