package play

import (
	"slices"
	"strings"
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
	if vod[len(vod)-1] != HLSMedia || !slices.Contains(vod, "seg%05d.m4s") {
		t.Errorf("noms de fichiers : %v", vod)
	}
}

// HEVC recopié (« hev1 », « dvhe ») : marquage Apple ; H.264 ou déjà « hvc1 » : rien à changer.
func TestAppleVideoTag(t *testing.T) {
	for head, want := range map[string]string{
		"....stsd....hev1....hvcC": "hvc1",
		"....stsd....dvhe....dvcC": "hvc1", // profil illisible : image de base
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

// Nom de codec HEVC (RFC 6381) et liste maître : Main 10 niveau 5.1, HDR10 (PQ) ; rien pour une vidéo H.264.
func TestHLSMaster(t *testing.T) {
	hvcc := []byte{1, 0x02, 0x20, 0, 0, 0, 0xB0, 0, 0, 0, 0, 0, 153}
	if got := hevcCodec(hvcc); got != "hvc1.2.4.L153.B0" {
		t.Errorf("hevcCodec = %q", got)
	}
	mk := func(typ string, body []byte) []byte {
		b := []byte{0, 0, 0, byte(8 + len(body))}
		return append(append(b, typ...), body...)
	}
	head := append(mk("hvcC", hvcc), mk("colr", []byte{'n', 'c', 'l', 'x', 0, 9, 0, 16, 0, 9, 0})...)
	head = append(head, "mp4a"...)
	m := hlsMaster(head, 0)
	if !strings.Contains(m, `CODECS="hvc1.2.4.L153.B0,mp4a.40.2"`) || !strings.Contains(m, "VIDEO-RANGE=PQ") || !strings.HasSuffix(m, HLSMedia+"\n") {
		t.Errorf("liste maître : %q", m)
	}
	if hlsMaster([]byte("....avc1....avcC....mp4a"), 0) != "" {
		t.Error("H.264 : pas de liste maître attendue")
	}
}

// Dolby Vision : profil 8 (image HDR10 de base) en « hvc1 », profil 5 en « dvh1 ».
func TestAppleVideoTagDolby(t *testing.T) {
	dv := func(profile byte) []byte {
		head := []byte("....stsd....dvhe")
		return append(head, 0, 0, 0, 16, 'd', 'v', 'c', 'C', 1, 0, profile<<1, 0x30, 0, 0, 0, 0)
	}
	if got := appleVideoTag(dv(8)); got != "hvc1" {
		t.Errorf("profil 8 : %q", got)
	}
	if got := appleVideoTag(dv(5)); got != "dvh1" {
		t.Errorf("profil 5 : %q", got)
	}
}

// Son recopié pour Apple : annoncé dans la liste maître, y compris pour une vidéo H.264.
func TestHLSMasterAudio(t *testing.T) {
	avc := []byte{0, 0, 0, 12, 'a', 'v', 'c', 'C', 1, 0x64, 0, 0x28}
	if m := hlsMaster(append(avc, "ec-3"...), 0); !strings.Contains(m, `CODECS="avc1.640028,ec-3"`) {
		t.Errorf("H.264 + E-AC3 : %q", m)
	}
	if m := hlsMaster(append(avc, "mp4a"...), 0); m != "" {
		t.Errorf("H.264 + AAC : liste maître inutile, %q", m)
	}
}

// Dolby Vision 8.1 : image de base HDR10 en hvc1, Dolby Vision annoncé en SUPPLEMENTAL-CODECS ; profil 5 : dvh1, PQ
// même sans « colr ».
func TestHLSMasterDolbyVision(t *testing.T) {
	hvcc := []byte{0, 0, 0, 21, 'h', 'v', 'c', 'C', 1, 0x02, 0x20, 0, 0, 0, 0xB0, 0, 0, 0, 0, 0, 153}
	dv := func(profile, compat byte) []byte {
		head := append([]byte("....stsd....dvhe"), hvcc...)
		return append(head, 0, 0, 0, 16, 'd', 'v', 'c', 'C', 1, 0, profile<<1, 0x30, compat<<4, 0, 0, 0)
	}
	m := hlsMaster(dv(8, 1), 0)
	if !strings.Contains(m, `CODECS="hvc1.2.4.L153.B0",SUPPLEMENTAL-CODECS="dvh1.08.06/db1p"`) {
		t.Errorf("profil 8.1 : %q", m)
	}
	if m := hlsMaster(dv(8, 4), 0); !strings.Contains(m, `SUPPLEMENTAL-CODECS="dvh1.08.06/db4h"`) {
		t.Errorf("profil 8.4 : %q", m)
	}
	if m := hlsMaster(dv(5, 0), 0); !strings.Contains(m, `CODECS="dvh1.05.06"`) || !strings.Contains(m, "VIDEO-RANGE=PQ") || strings.Contains(m, "SUPPLEMENTAL") {
		t.Errorf("profil 5 : %q", m)
	}
}

// Débit du fichier connu : BANDWIDTH de la liste maître (+10 % pour le conteneur).
func TestHLSMasterBandwidth(t *testing.T) {
	hvcc := []byte{0, 0, 0, 21, 'h', 'v', 'c', 'C', 1, 0x02, 0x20, 0, 0, 0, 0xB0, 0, 0, 0, 0, 0, 153}
	if m := hlsMaster(append(hvcc, "mp4a"...), 15000000); !strings.Contains(m, "BANDWIDTH=16500000,") {
		t.Errorf("débit : %q", m)
	}
}
