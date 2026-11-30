package api

import "testing"

func TestSegName(t *testing.T) {
	for n, want := range map[int]string{0: "seg00000.m4s", 7: "seg00007.m4s", 12345: "seg12345.m4s"} {
		if got := segName(n); got != want {
			t.Errorf("segName(%d) = %q, attendu %q", n, got, want)
		}
	}
}
