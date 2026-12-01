package play

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math/bits"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// HLS : Safari (iPhone, iPad, Mac) et l'application iOS ne lisent pas un MP4 envoyé au fil de l'eau sans requêtes
// partielles (conversions, TV en direct). Pour eux, le MP4 fragmenté produit par Kinoria est découpé en segments HLS
// de quelques secondes, sans réencodage (simple recopie), dans un dossier temporaire servi par l'API.

// Listes d'une session HLS : HLSPlaylist est l'adresse donnée au lecteur. Pour une vidéo HEVC, c'est une liste maître
// (HLSMaster, écrite par Segment) qui annonce le codec et la plage dynamique et renvoie à la liste des segments
// (HLSMedia, écrite par ffmpeg) ; sans elle, iOS refuse la vidéo HDR. Sinon, HLSPlaylist sert directement HLSMedia.
const (
	HLSPlaylist = "index.m3u8"
	HLSMedia    = "media.m3u8"
	HLSMaster   = "master.m3u8"
)

// HLSArgs construit la commande ffmpeg qui découpe le MP4 fragmenté lu sur l'entrée standard en segments HLS (fMP4),
// lancée dans le dossier de la session : noms relatifs (ffmpeg écrit le segment d'initialisation dans son dossier courant).
// live : fenêtre glissante de quelques segments (TV en direct). Sinon, liste complète (type EVENT) et lecture de
// l'entrée au rythme de la vidéo après une avance d'une minute : le fournisseur n'est pas vidé à pleine vitesse et le
// dossier temporaire grossit au rythme du film, les segments déjà vus étant supprimés au fil de la lecture.
func HLSArgs(live bool, videoTag string) []string {
	args := []string{"-hide_banner", "-loglevel", "warning", "-nostats", "-nostdin"}
	if !live {
		args = append(args, "-readrate", "1.25", "-readrate_initial_burst", "60")
	}
	args = append(args,
		"-i", "pipe:0",
		// Vidéo et son seulement : une piste texte (chapitres du fichier d'origine) ferait échouer le découpage.
		"-map", "0:v:0", "-map", "0:a?", "-map_chapters", "-1", "-c", "copy")
	if videoTag != "" {
		args = append(args, "-tag:v", videoTag)
	}
	args = append(args,
		"-f", "hls", "-hls_time", "4", "-hls_segment_type", "fmp4",
		"-hls_fmp4_init_filename", "init.mp4",
		"-hls_segment_filename", "seg%05d.m4s")
	if live {
		args = append(args, "-hls_list_size", "6", "-hls_flags", "delete_segments+omit_endlist+independent_segments")
	} else {
		args = append(args, "-hls_list_size", "0", "-hls_playlist_type", "event", "-hls_flags", "independent_segments")
	}
	return append(args, HLSMedia)
}

// Segment découpe in en segments HLS dans dir jusqu'à la fin du flux ou l'annulation de ctx.
// bitrate donne le débit du fichier en bit/s (0 : inconnu), lu une fois les premiers octets arrivés.
func Segment(ctx context.Context, in io.Reader, dir string, live bool, bitrate func() int) error {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return ErrNoFFmpeg
	}
	// En-tête du MP4 fragmenté (description des pistes, au tout début) : marquage de la vidéo à corriger pour Apple.
	br := bufio.NewReaderSize(in, hlsPeek)
	head, _ := br.Peek(hlsPeek)
	bw := 0
	if bitrate != nil {
		bw = bitrate()
	}
	if master := hlsMaster(head, bw); master != "" {
		if err := os.WriteFile(filepath.Join(dir, HLSMaster), []byte(master), 0o600); err != nil {
			return err
		}
	}
	cmd := exec.CommandContext(ctx, bin, HLSArgs(live, appleVideoTag(head))...) // #nosec G204 -- ffmpeg trouvé dans le PATH, arguments internes
	cmd.Dir = dir
	cmd.Stdin = br
	stderr := &stderrCapture{}
	cmd.Stderr = stderr
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil && ctx.Err() == nil {
		return fmt.Errorf("découpage HLS : %w %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// hlsPeek : octets lus d'avance pour trouver la description des pistes (quelques Ko en tête du MP4 fragmenté).
const hlsPeek = 256 << 10

// appleVideoTag renvoie le marquage vidéo attendu par Apple quand ffmpeg en a écrit un autre. Une vidéo HEVC
// recopiée d'un MKV est marquée « hev1 » (« dvhe » en Dolby Vision) : Safari et iOS ne lisent que « hvc1 » (« dvh1 »).
// head : début du flux, où se trouve la description des pistes ; vide si rien à corriger.
func appleVideoTag(head []byte) string {
	// Seulement la description des pistes, avant le premier fragment : pas de faux positif dans les images.
	head = trackHeader(head)
	switch {
	case bytes.Contains(head, []byte("dvhe")):
		// Dolby Vision : les profils 7 et 8 portent une image HDR10 de base, lue partout en « hvc1 » (iOS ne lit
		// pas toujours le profil 8 en Dolby Vision) ; le profil 5 n'existe qu'en Dolby Vision.
		if dvProfile(head) == 5 {
			return "dvh1"
		}
		return "hvc1"
	case bytes.Contains(head, []byte("hev1")):
		return "hvc1"
	}
	return ""
}

// dvProfile renvoie le profil Dolby Vision (boîte dvcC ou dvvC), 0 sans Dolby Vision.
func dvProfile(head []byte) int {
	if c := dvConfig(head); c != nil {
		return int(c[2]>>1) & 0x7f
	}
	return 0
}

// dvConfig renvoie la configuration Dolby Vision (contenu de dvcC ou dvvC, au moins 5 octets), nil sans Dolby Vision.
func dvConfig(head []byte) []byte {
	for _, typ := range []string{"dvcC", "dvvC"} {
		if c := box(head, typ); len(c) >= 5 {
			return c
		}
	}
	return nil
}

// dvLevel : niveau Dolby Vision de la configuration.
func dvLevel(c []byte) int {
	return int((c[2]&1)<<5 | c[3]>>3)
}

// trackHeader renvoie la description des pistes : le début du flux, avant le premier fragment.
func trackHeader(head []byte) []byte {
	if i := bytes.Index(head, []byte("moof")); i >= 0 {
		return head[:i]
	}
	return head
}

// box renvoie le contenu de la première boîte MP4 de ce type (sans son en-tête de 8 octets), nil si absente.
func box(data []byte, typ string) []byte {
	i := bytes.Index(data, []byte(typ))
	if i < 4 {
		return nil
	}
	size := int(binary.BigEndian.Uint32(data[i-4 : i]))
	if size < 8 || i-4+size > len(data) {
		return nil
	}
	return data[i+4 : i-4+size]
}

// hlsMaster construit la liste maître d'une vidéo HEVC (Dolby Vision compris) : codec exact (RFC 6381) et plage
// dynamique (PQ, HLG ou SDR) lus dans la description des pistes. Vide pour une autre vidéo (H.264 : inutile).
func hlsMaster(head []byte, bandwidth int) string {
	head = trackHeader(head)
	audio := audioCodec(head)
	codec := hevcCodec(box(head, "hvcC"))
	if codec == "" {
		// H.264 : liste maître seulement pour annoncer un son autre que l'AAC (AC3, E-AC3 recopiés).
		a := box(head, "avcC")
		if len(a) < 4 || audio == "" || audio == "mp4a.40.2" {
			return ""
		}
		codec = fmt.Sprintf("avc1.%02X%02X%02X", a[1], a[2], a[3])
	}
	tag := appleVideoTag(head)
	dv := dvConfig(head)
	supplemental := ""
	switch {
	case tag == "dvh1" && dv != nil:
		codec = fmt.Sprintf("dvh1.%02d.%02d", dvProfile(head), dvLevel(dv))
	case tag == "hvc1" && dv != nil && dvProfile(head) == 8:
		// Dolby Vision 8.1 (base HDR10) ou 8.4 (base HLG) : image de base en hvc1, Dolby Vision annoncé en plus pour
		// les appareils qui le lisent (les autres l'ignorent et gardent le HDR10 ou le HLG).
		switch compat := dv[4] >> 4; compat {
		case 1:
			supplemental = fmt.Sprintf(",SUPPLEMENTAL-CODECS=\"dvh1.08.%02d/db1p\"", dvLevel(dv))
		case 4:
			supplemental = fmt.Sprintf(",SUPPLEMENTAL-CODECS=\"dvh1.08.%02d/db4h\"", dvLevel(dv))
		}
	}
	codecs := codec
	if audio != "" {
		codecs += "," + audio
	}
	vrange := "SDR"
	if c := box(head, "colr"); len(c) >= 8 && string(c[:4]) == "nclx" {
		switch binary.BigEndian.Uint16(c[6:8]) { // caractéristiques de transfert
		case 16:
			vrange = "PQ"
		case 18:
			vrange = "HLG"
		}
	}
	if tag == "dvh1" {
		vrange = "PQ" // Dolby Vision 5 : souvent sans « colr », c'est pourtant du PQ
	}
	// Résolution (sans elle, iOS écarte la 4K) et débit : celui du fichier (+10 % pour le conteneur) s'il est connu,
	// sinon un débit plausible pour cette définition.
	w, h := videoSize(head)
	rate, res := 8000000, ""
	if w > 0 && h > 0 {
		res = fmt.Sprintf(",RESOLUTION=%dx%d", w, h)
		switch {
		case h >= 1600 || w >= 3000:
			rate = 20000000
		case h <= 800:
			rate = 4000000
		}
	}
	if bandwidth > 0 {
		rate = bandwidth + bandwidth/10
	}
	return fmt.Sprintf("#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-INDEPENDENT-SEGMENTS\n"+
		"#EXT-X-STREAM-INF:BANDWIDTH=%d,CODECS=\"%s\"%s%s,VIDEO-RANGE=%s\n%s\n", rate, codecs, supplemental, res, vrange, HLSMedia)
}

// videoSize lit la largeur et la hauteur dans la description de la piste vidéo (entrée hvc1, hev1, dvh1, dvhe, avc1).
func videoSize(head []byte) (int, int) {
	for _, typ := range []string{"hvc1", "hev1", "dvh1", "dvhe", "avc1", "avc3"} {
		if e := box(head, typ); len(e) >= 28 {
			return int(binary.BigEndian.Uint16(e[24:26])), int(binary.BigEndian.Uint16(e[26:28]))
		}
	}
	return 0, 0
}

// audioCodec renvoie le nom (RFC 6381) du son décrit dans l'en-tête : AC3, E-AC3 (recopiés pour Apple) ou AAC-LC.
func audioCodec(head []byte) string {
	switch {
	case bytes.Contains(head, []byte("ec-3")):
		return "ec-3"
	case bytes.Contains(head, []byte("ac-3")):
		return "ac-3"
	case bytes.Contains(head, []byte("mp4a")):
		return "mp4a.40.2"
	}
	return ""
}

// hevcCodec traduit l'enregistrement de configuration HEVC (boîte hvcC) en nom de codec RFC 6381, par exemple
// « hvc1.2.4.L153.B0 » (Main 10, niveau 5.1). Vide si la boîte est absente ou trop courte.
func hevcCodec(c []byte) string {
	if len(c) < 13 {
		return ""
	}
	space, tier, profile := c[1]>>6, (c[1]>>5)&1, c[1]&0x1f
	compat := bits.Reverse32(binary.BigEndian.Uint32(c[2:6]))
	var b strings.Builder
	b.WriteString("hvc1.")
	if space > 0 {
		b.WriteByte('A' + space - 1)
	}
	fmt.Fprintf(&b, "%d.%X.", profile, compat)
	if tier == 1 {
		b.WriteByte('H')
	} else {
		b.WriteByte('L')
	}
	fmt.Fprintf(&b, "%d", c[12])
	constraints := c[6:12]
	for len(constraints) > 0 && constraints[len(constraints)-1] == 0 {
		constraints = constraints[:len(constraints)-1]
	}
	for _, x := range constraints {
		fmt.Fprintf(&b, ".%X", x)
	}
	return b.String()
}

// HLSFile indique si name est un fichier qu'une session HLS peut servir (liste, segment d'initialisation, segments).
func HLSFile(name string) bool {
	if name == HLSPlaylist || name == HLSMedia || name == "init.mp4" {
		return true
	}
	_, ok := HLSSegment(name)
	return ok
}

// HLSSegment renvoie le numéro d'un segment (seg00042.m4s → 42).
func HLSSegment(name string) (int, bool) {
	if len(name) != len("seg00000.m4s") || !strings.HasPrefix(name, "seg") || !strings.HasSuffix(name, ".m4s") {
		return 0, false
	}
	n := 0
	for _, c := range name[3:8] {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}
