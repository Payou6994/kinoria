package play

import (
	"io"
	"net/http"
)

// TV en direct : le flux d'une chaîne (MPEG-TS sans fin) est converti à la volée en MP4 fragmenté que tout navigateur
// lit. L'image est copiée telle quelle (H.264 le plus souvent), seul le son passe en AAC stéréo.

// LiveArgs construit la commande ffmpeg d'une chaîne, lue sur l'entrée standard (flux MPEG-TS de la diffusion
// partagée). Pas de saut possible : la lecture part toujours du direct. joining : le spectateur rejoint une
// diffusion en cours ; son flux commence au milieu d'un groupe d'images, l'analyse doit aller jusqu'à la prochaine
// image complète (paramètres vidéo).
func LiveArgs(joining bool) []string {
	// Analyse du flux raccourcie (5 s par défaut) : une chaîne qui s'ouvre démarre sur une image complète, ses pistes
	// sont connues en 2 s.
	probe, analyze := "2000000", "2000000"
	if joining {
		probe, analyze = "16000000", "6000000"
	}
	return []string{"-hide_banner", "-loglevel", "info", "-nostats",
		// Flux diffusé : horodatage reconstruit et paquets abîmés écartés plutôt que d'arrêter la conversion.
		"-fflags", "+genpts+discardcorrupt",
		"-probesize", probe, "-analyzeduration", analyze,
		"-f", "mpegts", "-i", "pipe:0",
		"-map", "0:v:0?", "-map", "0:a:0?",
		"-c:v", "copy",
		"-c:a", "aac", "-ac", "2", "-b:a", "160k",
		"-sn", "-dn", "-map_chapters", "-1",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4", "pipe:1"}
}

// ServeLive convertit une chaîne pour le navigateur, jusqu'à ce que le spectateur la quitte. Le flux vient de la
// diffusion partagée de la chaîne (key) : open n'est appelée que si personne ne la regarde déjà.
func (p *Player) ServeLive(w http.ResponseWriter, r *http.Request, key string, open func() (io.ReadCloser, func(), error)) error {
	sub, err := p.hub.Join(key, open)
	if err != nil {
		return err
	}
	defer sub.Close()
	_, err = runFFmpegInput(w, r, "direct", 0, LiveArgs(sub.Joined()), nil, sub)
	return err
}

// LiveViewers renvoie le nombre de spectateurs d'une chaîne (0 : pas diffusée, son ouverture prendra une connexion).
func (p *Player) LiveViewers(key string) int { return p.hub.Viewers(key) }
