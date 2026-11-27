package play

import (
	"net/http"

	"kinoria/internal/source"
)

// TV en direct : le flux d'une chaîne (MPEG-TS sans fin) est converti à la volée en MP4 fragmenté que tout navigateur
// lit. L'image est copiée telle quelle (H.264 le plus souvent), seul le son passe en AAC stéréo.

// LiveArgs construit la commande ffmpeg d'une chaîne. Pas de saut possible : la lecture part toujours du direct.
func LiveArgs(input string) []string {
	return []string{"-hide_banner", "-loglevel", "info", "-nostats", "-nostdin",
		"-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_delay_max", "5", "-seekable", "0",
		// Flux diffusé : horodatage reconstruit et paquets abîmés écartés plutôt que d'arrêter la conversion.
		"-fflags", "+genpts+discardcorrupt",
		// Analyse du flux raccourcie (5 s par défaut) : la chaîne démarre plus vite, les pistes sont connues en 2 s.
		"-probesize", "2000000", "-analyzeduration", "2000000",
		"-i", input,
		"-map", "0:v:0?", "-map", "0:a:0?",
		"-c:v", "copy",
		"-c:a", "aac", "-ac", "2", "-b:a", "160k",
		"-sn", "-dn",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4", "pipe:1"}
}

// ServeLive convertit le flux d'une chaîne pour le navigateur, jusqu'à ce que le spectateur la quitte.
func (p *Player) ServeLive(w http.ResponseWriter, r *http.Request, src source.Source, t source.Ref) error {
	input, done, err := p.relay.register(src, t)
	if err != nil {
		return err
	}
	defer done()
	_, err = runFFmpeg(w, r, "direct", 0, LiveArgs(input), nil)
	return err
}
