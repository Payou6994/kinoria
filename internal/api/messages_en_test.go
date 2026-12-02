package api

import (
	"strings"
	"testing"
)

// Les clés de messagesEN sont comparées au texte exact, sans espace autour.
func TestMessagesENKeys(t *testing.T) {
	for fr, en := range messagesEN {
		if fr != strings.TrimSpace(fr) || fr == "" {
			t.Errorf("clé avec espaces : %q", fr)
		}
		if strings.TrimSpace(en) == "" {
			t.Errorf("traduction vide : %q", fr)
		}
	}
	// Les modèles sont compilés au chargement (regexp.MustCompile) : on vérifie seulement qu'ils ont une traduction.
	for _, p := range patternsEN {
		if p.re == nil || p.en == "" {
			t.Errorf("modèle incomplet : %v", p.re)
		}
	}
}

// Messages réels de chaque domaine, avec leurs parties variables.
func TestTranslateENMessages(t *testing.T) {
	cases := map[string]string{
		// Comptes et accès
		"identifiant ou mot de passe incorrect\n":        "incorrect username or password",
		"mot de passe trop court (8 caractères minimum)": "password too short (8 characters minimum)",
		// Lecture : limites et connexions occupées
		"Votre compte est limité à 3 lectures simultanées : arrêtez-en une pour lancer celle-ci.":                                                                                                                       "Your account is limited to 3 simultaneous streams: stop one to start this one.",
		"La connexion de l'abonnement est utilisée : alice regarde le film « Dune » depuis 1 h 05. Arrêtez une lecture pour lancer celle-ci.":                                                                           "The subscription connection is in use: alice has been watching the movie “Dune” for 1 h 05 min. Stop a playback to start this one.",
		"Les connexions de l'abonnement sont utilisées : alice regarde le film « Dune » depuis 3 min ; quelqu'un regarde la série « Dark » (S1E2) depuis moins d'une minute. Arrêtez une lecture pour lancer celle-ci.": "The subscription connections are in use: alice has been watching the movie “Dune” for 3 min; someone has been watching the series “Dark” (S1E2) for less than a minute. Stop a playback to start this one.",
		"Ce navigateur ne lit pas la vidéo HEVC de ce film et le transcodage matériel n'est pas disponible sur le serveur. (détection en cours) Essayez Safari, Edge ou Chrome à jour.":                                 "This browser can't play this movie's HEVC video and hardware transcoding isn't available on the server. (detecting…) Try Safari, Edge or up-to-date Chrome.",
		"La conversion a échoué : Invalid data found\nwhen processing input":                                                                                                                                            "Conversion failed: Invalid data found\nwhen processing input",
		// Matériel
		"/dev/dri/renderD128 inaccessible (permission denied) : ajoutez « group_add: [\"105\"] » au conteneur": "/dev/dri/renderD128 not accessible (permission denied): add “group_add: [\"105\"]” to the container",
		"décodage HEVC 10 bits par le GPU impossible (pilote par défaut : exit status 1 No VA display)":        "GPU HEVC 10-bit decoding failed (driver default: exit status 1 No VA display)",
		// Compte Xtream et réglages
		"compte actif · essai · expire le 29/09/2027 · 1 connexion(s) active(s) sur 2": "account active · trial · expires 29/09/2027 · 1 of 2 connection(s) active",
		"identifiants Xtream refusés ou compte inactif (statut : Expired)":             "Xtream credentials rejected or account inactive (status: Expired)",
		"xtream connexion : HTTP 404":                                        "xtream login: HTTP 404",
		"xtream get_vod_streams : le serveur demande de ralentir (HTTP 429)": "xtream get_vod_streams: the server asks to slow down (HTTP 429)",
		"règle 2 : motif invalide (missing closing ))":                       "rule 2: invalid pattern (missing closing ))",
		// Synchronisation, guide, TMDb
		"1200 films sur 5000 ont disparu chez le fournisseur : suppression suspendue par prudence": "1200 of 5000 movies are gone from the provider: deletion held back as a precaution",
		"guide des programmes non mis à jour : guide des programmes : epg.example injoignable":     "TV guide not updated: TV guide: epg.example unreachable",
		"tendance movie : tmdb trending movie: HTTP 401":                                           "trending movie: tmdb trending movie: HTTP 401",
		// Rangées et versions
		"Films · Action":                     "Movies · Action",
		"Top 10 des séries":                  "Top 10 series",
		"Version standard · AAC stéréo":      "Standard version · AAC stereo",
		"HD 1080 · VOSTFR · AAC 6 canaux":    "HD 1080 · VOSTFR · AAC 6 channels",
		"4K · HDR10 · 1 h 30":                "4K · HDR10 · 1 h 30 min",
		"un message que personne ne connaît": "un message que personne ne connaît",
	}
	for fr, want := range cases {
		if got := translateEN(fr); got != want && strings.TrimSpace(got) != want {
			t.Errorf("%q\n  obtenu : %q\n  attendu : %q", fr, got, want)
		}
	}
}
