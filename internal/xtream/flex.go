package xtream

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// Les serveurs Xtream renvoient un JSON très irrégulier selon les panneaux : nombres en texte, "" ou null pour zéro,
// objet unique au lieu d'une liste, {} ou false pour une liste vide, dates en timestamp ou en texte.
// Ces types acceptent toutes ces variantes sans jamais échouer.

// Int lit un entier écrit en nombre, en texte, vide ou null.
type Int int64

func (n *Int) UnmarshalJSON(b []byte) error {
	*n = Int(parseNumber(b))
	return nil
}

// Float lit un décimal écrit en nombre, en texte (point ou virgule), vide ou null.
type Float float64

func (f *Float) UnmarshalJSON(b []byte) error {
	*f = Float(parseNumber(b))
	return nil
}

func parseNumber(b []byte) float64 {
	s := strings.TrimSpace(string(b))
	s = strings.Trim(s, `"`)
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", ".")
	if s == "" || s == "null" || s == "false" {
		return 0
	}
	if s == "true" {
		return 1
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return f
}

// String lit un texte, ou un nombre écrit sans guillemets ; null donne "".
type String string

func (s *String) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	switch {
	case len(b) == 0 || string(b) == "null" || string(b) == "false" || string(b) == "true":
		*s = ""
	case b[0] == '"':
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			*s = ""
			return nil
		}
		*s = String(strings.TrimSpace(v))
	case b[0] == '[' || b[0] == '{':
		*s = ""
	default:
		*s = String(string(b))
	}
	return nil
}

// ID lit un identifiant de fiche externe (tmdb, imdb) ; "0", "" et null signifient « aucun ».
type ID string

func (id *ID) UnmarshalJSON(b []byte) error {
	var s String
	_ = s.UnmarshalJSON(b)
	v := strings.TrimSpace(string(s))
	if v == "0" || strings.EqualFold(v, "null") {
		v = ""
	}
	*id = ID(v)
	return nil
}

// List lit une liste, ou un objet unique (liste d'un élément), ou {} / false / null (liste vide).
// Les éléments illisibles sont ignorés.
type List[T any] []T

func (l *List[T]) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	*l = nil
	if len(b) == 0 {
		return nil
	}
	switch b[0] {
	case '[':
		var raw []json.RawMessage
		if err := json.Unmarshal(b, &raw); err != nil {
			return nil
		}
		for _, r := range raw {
			var v T
			if json.Unmarshal(r, &v) == nil {
				*l = append(*l, v)
			}
		}
	case '{':
		if string(b) == "{}" {
			return nil
		}
		var v T
		if json.Unmarshal(b, &v) == nil {
			*l = append(*l, v)
		}
	}
	return nil
}

// Time lit une date d'ajout : timestamp Unix (nombre ou texte), « 22/05/2024 10:00:00 », « 2024-05-22 10:00:00 »,
// « 2024-05-22 ». Une date illisible donne le temps zéro.
type Time struct{ time.Time }

var timeLayouts = []string{
	"2006-01-02 15:04:05", "2006-01-02T15:04:05Z07:00", "2006-01-02T15:04:05", "2006-01-02",
	"02/01/2006 15:04:05", "02/01/2006 15:04", "02/01/2006", "02-01-2006",
}

func (t *Time) UnmarshalJSON(b []byte) error {
	var s String
	_ = s.UnmarshalJSON(b)
	t.Time = ParseTime(string(s))
	return nil
}

// ParseTime applique les mêmes règles que Time à un texte.
func ParseTime(v string) time.Time {
	v = strings.TrimSpace(v)
	if v == "" || v == "0" {
		return time.Time{}
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		if n > 1e12 { // millisecondes
			n /= 1000
		}
		return time.Unix(n, 0).UTC()
	}
	for _, l := range timeLayouts {
		if t, err := time.Parse(l, v); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// Duration lit une durée en secondes (nombre ou texte) ou au format « HH:MM:SS ».
type Duration int

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s String
	_ = s.UnmarshalJSON(b)
	*d = Duration(ParseDuration(string(s)))
	return nil
}

// ParseDuration renvoie une durée en secondes à partir de « 6240 », « 01:44:00 » ou « 104:00 ».
func ParseDuration(v string) int {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if !strings.Contains(v, ":") {
		f, _ := strconv.ParseFloat(v, 64)
		return int(f)
	}
	total := 0
	for _, p := range strings.Split(v, ":") {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return 0
		}
		total = total*60 + n
	}
	return total
}

// Obj lit un objet ; une liste ([] pour « rien »), false ou null donnent la valeur zéro.
type Obj[T any] struct{ V T }

func (o *Obj[T]) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	var zero T
	o.V = zero
	if len(b) > 0 && b[0] == '{' {
		_ = json.Unmarshal(b, &o.V)
	}
	return nil
}
