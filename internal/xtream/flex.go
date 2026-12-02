package xtream

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// Xtream servers return very irregular JSON depending on the panel: numbers as text, "" or null for zero,
// single object instead of a list, {} or false for an empty list, dates as timestamps or text.
// These types accept all these variants and never fail.

// Int reads an integer written as a number, as text, empty or null.
type Int int64

func (n *Int) UnmarshalJSON(b []byte) error {
	*n = Int(parseNumber(b))
	return nil
}

// Float reads a decimal written as a number, as text (dot or comma), empty or null.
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

// String reads a text, or a number written without quotes; null gives "".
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

// ID reads an external record id (tmdb, imdb); "0", "" and null mean "none".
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

// List reads a list, or a single object (one-element list), or {} / false / null (empty list).
// Unreadable elements are ignored.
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

// Time reads a date added: Unix timestamp (number or text), "22/05/2024 10:00:00", "2024-05-22 10:00:00",
// "2024-05-22". An unreadable date gives the zero time.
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

// ParseTime applies the same rules as Time to a text.
func ParseTime(v string) time.Time {
	v = strings.TrimSpace(v)
	if v == "" || v == "0" {
		return time.Time{}
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		if n > 1e12 { // milliseconds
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

// Duration reads a duration in seconds (number or text) or in "HH:MM:SS" format.
type Duration int

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s String
	_ = s.UnmarshalJSON(b)
	*d = Duration(ParseDuration(string(s)))
	return nil
}

// ParseDuration returns a duration in seconds from "6240", "01:44:00" or "104:00".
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

// Obj reads an object; a list ([] for "nothing"), false or null give the zero value.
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
