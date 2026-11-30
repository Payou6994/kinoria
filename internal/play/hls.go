package play

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

// HLS : Safari (iPhone, iPad, Mac) et l'application iOS ne lisent pas un MP4 envoyé au fil de l'eau sans requêtes
// partielles (conversions, TV en direct). Pour eux, le MP4 fragmenté produit par Kinoria est découpé en segments HLS
// de quelques secondes, sans réencodage (simple recopie), dans un dossier temporaire servi par l'API.

// HLSPlaylist est le nom de la liste de lecture d'une session HLS.
const HLSPlaylist = "index.m3u8"

// HLSArgs construit la commande ffmpeg qui découpe le MP4 fragmenté lu sur l'entrée standard en segments HLS (fMP4),
// lancée dans le dossier de la session : noms relatifs (ffmpeg écrit le segment d'initialisation dans son dossier courant).
// live : fenêtre glissante de quelques segments (TV en direct). Sinon, liste complète (type EVENT) et lecture de
// l'entrée au rythme de la vidéo après une avance d'une minute : le fournisseur n'est pas vidé à pleine vitesse et le
// dossier temporaire grossit au rythme du film, les segments déjà vus étant supprimés au fil de la lecture.
func HLSArgs(live bool) []string {
	args := []string{"-hide_banner", "-loglevel", "warning", "-nostats", "-nostdin"}
	if !live {
		args = append(args, "-readrate", "1.25", "-readrate_initial_burst", "60")
	}
	args = append(args,
		"-i", "pipe:0",
		"-map", "0", "-c", "copy",
		"-f", "hls", "-hls_time", "4", "-hls_segment_type", "fmp4",
		"-hls_fmp4_init_filename", "init.mp4",
		"-hls_segment_filename", "seg%05d.m4s")
	if live {
		args = append(args, "-hls_list_size", "6", "-hls_flags", "delete_segments+omit_endlist+independent_segments")
	} else {
		args = append(args, "-hls_list_size", "0", "-hls_playlist_type", "event", "-hls_flags", "independent_segments")
	}
	return append(args, HLSPlaylist)
}

// Segment découpe in en segments HLS dans dir jusqu'à la fin du flux ou l'annulation de ctx.
func Segment(ctx context.Context, in io.Reader, dir string, live bool) error {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return ErrNoFFmpeg
	}
	cmd := exec.CommandContext(ctx, bin, HLSArgs(live)...) // #nosec G204 -- ffmpeg trouvé dans le PATH, arguments internes
	cmd.Dir = dir
	cmd.Stdin = in
	stderr := &stderrCapture{}
	cmd.Stderr = stderr
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil && ctx.Err() == nil {
		return fmt.Errorf("découpage HLS : %w %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// HLSFile indique si name est un fichier qu'une session HLS peut servir (liste, segment d'initialisation, segments).
func HLSFile(name string) bool {
	if name == HLSPlaylist || name == "init.mp4" {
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
