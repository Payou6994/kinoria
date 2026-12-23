package play

import (
	"slices"
	"strings"
	"testing"
)

// Only the playlist, the initialisation segment and numbered segments are served (no arbitrary path).
func TestHLSFile(t *testing.T) {
	for name, want := range map[string]bool{
		"index.m3u8": true, "init.mp4": true, "seg00000.m4s": true, "seg01234.m4s": true,
		"seg1.m4s": false, "seg0000a.m4s": false, "../index.m3u8": false, "seg00001.mp4": false, "": false,
	} {
		if got := HLSFile(name); got != want {
			t.Errorf("HLSFile(%q) = %v, expected %v", name, got, want)
		}
	}
	if n, ok := HLSSegment("seg00042.m4s"); !ok || n != 42 {
		t.Errorf("HLSSegment = %d %v", n, ok)
	}
}

// Movie: playback at the video's pace, full playlist; live: sliding window. Names relative to the folder.
func TestHLSArgs(t *testing.T) {
	vod, live := HLSArgs(false, ""), HLSArgs(true, "hvc1")
	if !slices.Contains(vod, "-readrate") || !slices.Contains(vod, "event") || slices.Contains(vod, "delete_segments+omit_endlist+independent_segments") {
		t.Errorf("movie: %v", vod)
	}
	if slices.Contains(live, "-readrate") || !slices.Contains(live, "delete_segments+omit_endlist+independent_segments") {
		t.Errorf("live: %v", live)
	}
	if slices.Contains(vod, "-tag:v") || !slices.Contains(live, "hvc1") {
		t.Errorf("video tag: %v / %v", vod, live)
	}
	if vod[len(vod)-1] != HLSMedia || !slices.Contains(vod, "seg%05d.m4s") {
		t.Errorf("file names: %v", vod)
	}
}

// Copied HEVC ("hev1", "dvhe"): Apple tag; H.264 or already "hvc1": nothing to change.
func TestAppleVideoTag(t *testing.T) {
	for head, want := range map[string]string{
		"....stsd....hev1....hvcC": "hvc1",
		"....stsd....dvhe....dvcC": "hvc1", // unreadable profile: base layer
		"....stsd....hvc1....hvcC": "",
		"....stsd....avc1....avcC": "",
		"....avc1....moof..hev1..": "",
		"":                         "",
	} {
		if got := appleVideoTag([]byte(head)); got != want {
			t.Errorf("appleVideoTag(%q) = %q, expected %q", head, got, want)
		}
	}
}

// HEVC codec name (RFC 6381) and master playlist: Main 10 level 5.1, HDR10 (PQ); nothing for an H.264 video.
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
		t.Errorf("master playlist: %q", m)
	}
	if hlsMaster([]byte("....avc1....avcC....mp4a"), 0) != "" {
		t.Error("H.264: no master playlist expected")
	}
}

// Dolby Vision: profile 8 (HDR10 base layer) as "hvc1", profile 5 as "dvh1".
func TestAppleVideoTagDolby(t *testing.T) {
	dv := func(profile byte) []byte {
		head := []byte("....stsd....dvhe")
		return append(head, 0, 0, 0, 16, 'd', 'v', 'c', 'C', 1, 0, profile<<1, 0x30, 0, 0, 0, 0)
	}
	if got := appleVideoTag(dv(8)); got != "hvc1" {
		t.Errorf("profile 8: %q", got)
	}
	if got := appleVideoTag(dv(5)); got != "dvh1" {
		t.Errorf("profile 5: %q", got)
	}
}

// Audio copied for Apple: announced in the master playlist, including for an H.264 video.
func TestHLSMasterAudio(t *testing.T) {
	avc := []byte{0, 0, 0, 12, 'a', 'v', 'c', 'C', 1, 0x64, 0, 0x28}
	if m := hlsMaster(append(avc, "ec-3"...), 0); !strings.Contains(m, `CODECS="avc1.640028,ec-3"`) {
		t.Errorf("H.264 + E-AC3: %q", m)
	}
	if m := hlsMaster(append(avc, "mp4a"...), 0); m != "" {
		t.Errorf("H.264 + AAC: master playlist not needed, %q", m)
	}
}

// Dolby Vision 8.1: HDR10 base layer as hvc1, Dolby Vision announced in SUPPLEMENTAL-CODECS; profile 5: dvh1, PQ
// even without "colr".
func TestHLSMasterDolbyVision(t *testing.T) {
	hvcc := []byte{0, 0, 0, 21, 'h', 'v', 'c', 'C', 1, 0x02, 0x20, 0, 0, 0, 0xB0, 0, 0, 0, 0, 0, 153}
	dv := func(profile, compat byte) []byte {
		head := append([]byte("....stsd....dvhe"), hvcc...)
		return append(head, 0, 0, 0, 16, 'd', 'v', 'c', 'C', 1, 0, profile<<1, 0x30, compat<<4, 0, 0, 0)
	}
	m := hlsMaster(dv(8, 1), 0)
	if !strings.Contains(m, `CODECS="hvc1.2.4.L153.B0",SUPPLEMENTAL-CODECS="dvh1.08.06/db1p"`) {
		t.Errorf("profile 8.1: %q", m)
	}
	if m := hlsMaster(dv(8, 4), 0); !strings.Contains(m, `SUPPLEMENTAL-CODECS="dvh1.08.06/db4h"`) {
		t.Errorf("profile 8.4: %q", m)
	}
	if m := hlsMaster(dv(5, 0), 0); !strings.Contains(m, `CODECS="dvh1.05.06"`) || !strings.Contains(m, "VIDEO-RANGE=PQ") || strings.Contains(m, "SUPPLEMENTAL") {
		t.Errorf("profile 5: %q", m)
	}
}

// ffmpeg writes a copied Dolby Vision video under the names of ordinary HEVC (hev1, or hvc1 from an MP4): its
// description alone tells what it is.
func TestHLSMasterDolbyVisionUnderHEVCName(t *testing.T) {
	hvcc := []byte{0, 0, 0, 21, 'h', 'v', 'c', 'C', 1, 0x02, 0x20, 0, 0, 0, 0xB0, 0, 0, 0, 0, 0, 153}
	for _, name := range []string{"hev1", "hvc1"} {
		dv := func(profile, compat byte) []byte {
			head := append([]byte("....stsd...."+name), hvcc...)
			return append(head, 0, 0, 0, 16, 'd', 'v', 'c', 'C', 1, 0, profile<<1, 0x30, compat<<4, 0, 0, 0)
		}
		if m := hlsMaster(dv(8, 1), 0); !strings.Contains(m, `SUPPLEMENTAL-CODECS="dvh1.08.06/db1p"`) {
			t.Errorf("%s, profile 8.1: %q", name, m)
		}
		if got := appleVideoTag(dv(5, 0)); got != "dvh1" {
			t.Errorf("%s, profile 5: tag %q", name, got)
		}
	}
}

// Known file bitrate: BANDWIDTH of the master playlist (+10 % for the container).
func TestHLSMasterBandwidth(t *testing.T) {
	hvcc := []byte{0, 0, 0, 21, 'h', 'v', 'c', 'C', 1, 0x02, 0x20, 0, 0, 0, 0xB0, 0, 0, 0, 0, 0, 153}
	if m := hlsMaster(append(hvcc, "mp4a"...), 15000000); !strings.Contains(m, "BANDWIDTH=16500000,") {
		t.Errorf("bitrate: %q", m)
	}
}
