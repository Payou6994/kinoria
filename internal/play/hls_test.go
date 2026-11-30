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
	vod, live := HLSArgs(false), HLSArgs(true)
	if !slices.Contains(vod, "-readrate") || !slices.Contains(vod, "event") || slices.Contains(vod, "delete_segments+omit_endlist+independent_segments") {
		t.Errorf("film : %v", vod)
	}
	if slices.Contains(live, "-readrate") || !slices.Contains(live, "delete_segments+omit_endlist+independent_segments") {
		t.Errorf("direct : %v", live)
	}
	if vod[len(vod)-1] != HLSPlaylist || !slices.Contains(vod, "seg%05d.m4s") {
		t.Errorf("noms de fichiers : %v", vod)
	}
}
