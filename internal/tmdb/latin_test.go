package tmdb

import "testing"

func TestIsLatin(t *testing.T) {
	for _, s := range []string{"Masaki Suda", "Metehan Aygün", "Zoë Kravitz", "Đorđe Balašević"} {
		if !isLatin(s) {
			t.Errorf("%q devrait être latin", s)
		}
	}
	for _, s := range []string{"本木雅弘", "सिद्धार्थ मल्होत्रा", "이승룡", "", "—"} {
		if isLatin(s) {
			t.Errorf("%q ne devrait pas être latin", s)
		}
	}
}
