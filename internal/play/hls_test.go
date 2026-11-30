package play

import (
	"slices"
	"testing"
)

// Seuls la liste, le segment d'initialisation et les segments numérotés sont servis (pas de chemin arbitraire).
func TestHLSFile(t *testing.T) {
	for name, want := range map[string]bool{
		"index.m3u8": true, "init.mp4": true, "seg00000.m4s": true, "seg01234.m4s": true,
		"seg1.m4s": false, "seg0000a.m4s": false, "../index.m3u8": false, "seg00001.mp4": false, "": false,
	} {
		if got := HLSFile(name); got != want {
			t.Errorf("HLSFile(%q) = %v, attendu %v", name, got, want)
		}
	}
	if n, ok := HLSSegment("seg00042.m4s"); !ok || n != 42 {
		t.Errorf("HLSSegment = %d %v", n, ok)
	}
}

// Film : lecture au rythme de la vidéo, liste complète ; direct : fenêtre glissante. Noms relatifs au dossier.
func TestHLSArgs(t *testing.T) {
	vod, live := HLSArgs(false, ""), HLSArgs(true, "hvc1")
	if !slices.Contains(vod, "-readrate") || !slices.Contains(vod, "event") || slices.Contains(vod, "delete_segments+omit_endlist+independent_segments") {
		t.Errorf("film : %v", vod)
	}
	if slices.Contains(live, "-readrate") || !slices.Contains(live, "delete_segments+omit_endlist+independent_segments") {
		t.Errorf("direct : %v", live)
	}
	if slices.Contains(vod, "-tag:v") || !slices.Contains(live, "hvc1") {
		t.Errorf("marquage vidéo : %v / %v", vod, live)
	}
	if vod[len(vod)-1] != HLSPlaylist || !slices.Contains(vod, "seg%05d.m4s") {
		t.Errorf("noms de fichiers : %v", vod)
	}
}

// HEVC recopié (« hev1 », « dvhe ») : marquage Apple ; H.264 ou déjà « hvc1 » : rien à changer.
func TestAppleVideoTag(t *testing.T) {
	for head, want := range map[string]string{
		"....stsd....hev1....hvcC": "hvc1",
		"....stsd....dvhe....dvcC": "dvh1",
		"....stsd....hvc1....hvcC": "",
		"....stsd....avc1....avcC": "",
		"....avc1....moof..hev1..": "",
		"":                         "",
	} {
		if got := appleVideoTag([]byte(head)); got != want {
			t.Errorf("appleVideoTag(%q) = %q, attendu %q", head, got, want)
		}
	}
}
