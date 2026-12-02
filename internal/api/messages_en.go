package api

// messagesEN : messages du serveur (texte français exact, sans espace autour) → anglais. Voir i18n.go.
// Les textes viennent de internal/api et des erreurs des autres paquets qui remontent jusqu'à l'interface.
var messagesEN = map[string]string{
	// Requêtes et accès
	"erreur interne":              "internal error",
	"JSON invalide":               "invalid JSON",
	"id invalide":                 "invalid id",
	"kind=movie|series requis":    "kind=movie|series required",
	"name requis":                 "name required",
	"langue invalide":             "invalid language",
	"position invalide":           "invalid position",
	"paramètres invalides":        "invalid parameters",
	"origine refusée":             "origin not allowed",
	"connexion requise":           "sign-in required",
	"réservé aux administrateurs": "admins only",
	"trop d'essais, réessayez dans quelques instants": "too many attempts, try again in a moment",
	"adresse de flux attendue":                        "stream address expected",
	"image indisponible":                              "image unavailable",
	"valeur invalide":                                 "invalid value",
	"déjà existant":                                   "already exists",

	// Comptes, profils, invitations, sauvegarde
	"ce nom de profil est déjà pris":                                                            "this profile name is already taken",
	"nom invalide (1 à 30 caractères) ou langue inconnue":                                       "invalid name (1 to 30 characters) or unknown language",
	"mot de passe actuel incorrect":                                                             "current password is incorrect",
	"mot de passe trop court (8 caractères minimum)":                                            "password too short (8 characters minimum)",
	"identifiant invalide (1 à 40 caractères)":                                                  "invalid username (1 to 40 characters)",
	"un administrateur existe déjà":                                                             "an admin already exists",
	"impossible : c'est le dernier administrateur":                                              "not possible: this is the last admin",
	"identifiant ou mot de passe incorrect":                                                     "incorrect username or password",
	"cet identifiant existe déjà":                                                               "this username already exists",
	"cet identifiant est déjà pris":                                                             "this username is already taken",
	"vous ne pouvez pas supprimer votre propre compte":                                          "you can't delete your own account",
	"cette invitation n'est plus valable (déjà utilisée ou expirée)":                            "this invite is no longer valid (already used or expired)",
	"ce fichier n'est pas une sauvegarde de Kinoria (ou elle ne contient aucun administrateur)": "this file is not a Kinoria backup (or it has no admin)",
	"lectures simultanées : entre 0 (sans limite propre) et 20":                                 "simultaneous streams: between 0 (no own limit) and 20",

	// Réglages et assistant
	"aucune source n'est configurée":                                         "no source is configured",
	"une synchronisation est déjà en cours":                                  "a sync is already running",
	"URL Xtream invalide (http://hôte:port attendu)":                         "invalid Xtream URL (http://host:port expected)",
	"adresse du guide des programmes invalide (http:// ou https:// attendu)": "invalid TV guide address (http:// or https:// expected)",
	"lectures simultanées : entre 0 (automatique) et 20":                     "simultaneous streams: between 0 (automatic) and 20",
	"fréquence de synchronisation entre 15 min et 7 jours":                   "sync interval must be between 15 min and 7 days",
	"autre serveur : saisissez le mot de passe du compte":                    "different server: enter the account password",
	"adresse, utilisateur et mot de passe requis":                            "address, username and password required",
	"les catégories se choisissent avec une source Xtream":                   "categories can only be chosen with an Xtream source",
	"identifiants Xtream refusés ou compte inactif":                          "Xtream credentials rejected or account inactive",
	"aucune clé TMDb":  "no TMDb key",
	"clé TMDb refusée": "TMDb key rejected",
	"clé TMDb valide":  "TMDb key is valid",
	"actif":            "active",
	"essai":            "trial",
	"connexion":        "login", // action Xtream par défaut (« xtream connexion : … »)
	"toutes les connexions du fournisseur sont occupées": "all provider connections are in use",

	// Synchronisation
	"chaînes":              "channels",
	"guide des programmes": "TV guide",
	"aucun titre reçu pour « films » : catalogue conservé":  "no titles received for movies: catalog kept",
	"aucun titre reçu pour « séries » : catalogue conservé": "no titles received for series: catalog kept",
	"aucune chaîne reçue : liste des chaînes conservée":     "no channels received: channel list kept",
	"guide des programmes : adresse invalide":               "TV guide: invalid address",

	// Matériel
	"détection en cours": "detecting…",
	"par défaut":         "default",
	"ce fichier doit être converti, mais ffmpeg n'est pas installé sur le serveur": "this file needs converting, but ffmpeg is not installed on the server",

	// Lecture
	"la lecture des séries arrive avec les épisodes":                  "series playback comes with episodes",
	"cette source ne propose pas la TV en direct":                     "this source doesn't offer live TV",
	"ce titre n'est pas une série":                                    "this title is not a series",
	"épisode introuvable":                                             "episode not found",
	"épisode inconnu":                                                 "unknown episode",
	"épisodes inconnus : ouvrez la série pour les charger":            "unknown episodes: open the series to load them",
	"La conversion met trop de temps à démarrer.":                     "The conversion is taking too long to start.",
	"La conversion s'est arrêtée avant le premier segment.":           "The conversion stopped before the first segment.",
	"Cette lecture a été arrêtée par l'administrateur du serveur.":    "This playback was stopped by the server admin.",
	"Cette installation de Kinoria ne contient pas l'application TV.": "This Kinoria installation doesn't include the TV app.",
	"Les connexions de l'abonnement sont toutes utilisées (lecture ou TV en cours). Réessayez quand l'une d'elles se libère.":               "All subscription connections are in use (playback or live TV). Try again when one frees up.",
	"Votre compte est limité à une lecture à la fois : arrêtez celle en cours pour lancer celle-ci.":                                        "Your account is limited to one stream at a time: stop the current one to start this one.",
	"La connexion de l'abonnement est déjà utilisée par une autre lecture. Réessayez quand elle se libère.":                                 "The subscription connection is already used by another playback. Try again when it frees up.",
	"Toutes les connexions de l'abonnement sont utilisées. Réessayez quand l'une d'elles se libère.":                                        "All subscription connections are in use. Try again when one frees up.",
	"La connexion de l'abonnement est déjà utilisée hors de Kinoria (TV ou autre appareil). Réessayez quand elle se libère.":                "The subscription connection is already used outside Kinoria (TV or another device). Try again when it frees up.",
	"Les connexions de l'abonnement sont toutes utilisées hors de Kinoria (TV ou autre appareil). Réessayez quand l'une d'elles se libère.": "All subscription connections are used outside Kinoria (TV or another device). Try again when one frees up.",
	"quelqu'un":          "someone",
	"un épisode":         "an episode",
	"moins d'une minute": "less than a minute",
	"Firefox ne lit pas le HEVC : essayez Edge, Chrome ou Safari.":                                                "Firefox can't play HEVC: try Edge, Chrome or Safari.",
	"Essayez l'application Kinoria TV, ou un navigateur récent (Chrome à jour).":                                  "Try the Kinoria TV app, or a recent browser (up-to-date Chrome).",
	"Les navigateurs sous Linux lisent rarement le HEVC : essayez l'application Kinoria TV ou un appareil Apple.": "Browsers on Linux rarely play HEVC: try the Kinoria TV app or an Apple device.",
	"Essayez Edge, ou Chrome à jour (avec le décodage matériel du HEVC).":                                         "Try Edge, or up-to-date Chrome (with hardware HEVC decoding).",
	"Essayez Safari, Edge ou Chrome à jour.":                                                                      "Try Safari, Edge or up-to-date Chrome.",

	// Rangées de l'accueil et des pages Films / Séries
	"Nouveaux films":              "New movies",
	"Nouvelles séries":            "New series",
	"Films sortis récemment":      "Recently released movies",
	"Séries récentes":             "Recent series",
	"Les mieux notés":             "Top rated",
	"Les mieux notées":            "Top rated",
	"Ajoutés récemment":           "Recently added",
	"Sortis ces dernières années": "Released in recent years",
	"Années 2010":                 "2010s",
	"Années 2000":                 "2000s",
	"Années 90":                   "90s",
	"Classiques":                  "Classics",
	"Films ajoutés récemment":     "Recently added movies",
	"Séries ajoutées récemment":   "Recently added series",
	"Top 10 des films":            "Top 10 movies",
	"Top 10 des séries":           "Top 10 series",
	"Sortis récemment":            "Recently released",
	"Films les mieux notés":       "Top rated movies",
	"Séries les mieux notées":     "Top rated series",

	// Versions d'un film
	"Version standard": "Standard version",
}

// patternsEN : messages à valeurs variables (expression régulière sur le texte entier, groupes $1, $2… traduits à
// leur tour). L'ordre compte : les messages complets avant les fragments qu'ils contiennent.
var patternsEN = []patternEN{
	pattern(`le fournisseur refuse la lecture \(HTTP (\d+)\)`, "the provider refused playback (HTTP $1)"),
	// Lecture : conversion, limites, connexions occupées
	pattern(`La conversion a échoué : (.+)`, "Conversion failed: $1"),
	pattern(`La conversion s'est arrêtée avant le premier segment\. (.+)`, "The conversion stopped before the first segment. $1"),
	pattern(`découpage HLS : (.+)`, "HLS segmenting: $1"),
	pattern(`Ce navigateur ne lit pas la vidéo HEVC de ce film et le transcodage matériel n'est pas disponible sur le serveur\. \((.+)\) (.+)`,
		"This browser can't play this movie's HEVC video and hardware transcoding isn't available on the server. ($1) $2"),
	pattern(`Ce navigateur ne lit pas la vidéo HEVC de ce film et le transcodage matériel n'est pas disponible sur le serveur\. (.+)`,
		"This browser can't play this movie's HEVC video and hardware transcoding isn't available on the server. $1"),
	pattern(`Votre compte est limité à (\d+) lectures simultanées : arrêtez-en une pour lancer celle-ci\.`,
		"Your account is limited to $1 simultaneous streams: stop one to start this one."),
	pattern(`La connexion de l'abonnement est utilisée : (.+)\. Arrêtez une lecture pour lancer celle-ci\.`,
		"The subscription connection is in use: $1. Stop a playback to start this one."),
	pattern(`Les connexions de l'abonnement sont utilisées : (.+)\. Arrêtez une lecture pour lancer celle-ci\.`,
		"The subscription connections are in use: $1. Stop a playback to start this one."),
	pattern(`(.+? regarde .+? depuis .+?) ; (.+)`, "$1; $2"),
	pattern(`(.+?) regarde (.+) depuis (.+)`, "$1 has been watching $2 for $3"),
	pattern(`(\d+) h (\d{2})`, "$1 h $2 min"),
	pattern(`le film « (.+) »`, "the movie “$1”"),
	pattern(`la série « (.+) » \((.+)\)`, "the series “$1” ($2)"),
	pattern(`la chaîne (.+)`, "the channel $1"),
	pattern(`envoi de la sauvegarde interrompu : (.+)`, "backup upload interrupted: $1"),

	// Matériel (transcodage VAAPI)
	pattern(`(.+) absent : ajoutez « devices: \[/dev/dri:/dev/dri\] » au conteneur`,
		"$1 missing: add “devices: [/dev/dri:/dev/dri]” to the container"),
	pattern(`(.+) inaccessible \((.+)\) : ajoutez « group_add: \["(\d+)"\] » au conteneur`,
		`$1 not accessible ($2): add “group_add: ["$3"]” to the container`),
	pattern(`(.+) inaccessible \((.+)\)`, "$1 not accessible ($2)"),
	pattern(`encodage H\.264 VAAPI impossible : (.+)`, "VAAPI H.264 encoding failed: $1"),
	pattern(`décodage HEVC 10 bits par le GPU impossible \(pilote (.+?) : (.+)\)`, "GPU HEVC 10-bit decoding failed (driver $1: $2)"),

	// Compte Xtream (tableau de bord, test de l'assistant)
	pattern(`identifiants Xtream refusés ou compte inactif \(statut : (.+)\)`, "Xtream credentials rejected or account inactive (status: $1)"),
	pattern(`compte (.+)`, "account $1"),
	pattern(`expire le (\d{2})/(\d{2})/(\d{4})`, "expires $1/$2/$3"),
	pattern(`(\d+) connexion\(s\) active\(s\) sur (\d+)`, "$1 of $2 connection(s) active"),
	pattern(`xtream (\S+) : le serveur demande de ralentir \(HTTP (\d+)\)`, "xtream $1: the server asks to slow down (HTTP $2)"),
	pattern(`xtream (\S+) : réponse illisible`, "xtream $1: unreadable response"),
	pattern(`xtream (\S+) : (.+)`, "xtream $1: $2"),
	pattern(`lecture Xtream : HTTP (\d+)`, "Xtream playback: HTTP $1"),

	// Réglages : règles de versions
	pattern(`règle (\d+) : « motif=ÉTIQUETTE » attendu`, "rule $1: “pattern=LABEL” expected"),
	pattern(`règle (\d+) : motif invalide \((.+)\)`, "rule $1: invalid pattern ($2)"),

	// Synchronisation, guide des programmes, TMDb
	pattern(`(\d+) films sur (\d+) ont disparu chez le fournisseur : suppression suspendue par prudence`,
		"$1 of $2 movies are gone from the provider: deletion held back as a precaution"),
	pattern(`(\d+) séries sur (\d+) ont disparu chez le fournisseur : suppression suspendue par prudence`,
		"$1 of $2 series are gone from the provider: deletion held back as a precaution"),
	pattern(`(\d+) chaînes sur (\d+) ont disparu chez le fournisseur : suppression suspendue par prudence`,
		"$1 of $2 channels are gone from the provider: deletion held back as a precaution"),
	pattern(`chaînes non mises à jour : (.+)`, "channels not updated: $1"),
	pattern(`guide des programmes non mis à jour : (.+)`, "TV guide not updated: $1"),
	pattern(`guide des programmes : aucune émission pour les chaînes importées \((\d+) lues\)`,
		"TV guide: no programmes for the imported channels ($1 read)"),
	pattern(`guide des programmes illisible : (.+)`, "unreadable TV guide: $1"),
	pattern(`guide des programmes : (.+) injoignable`, "TV guide: $1 unreachable"),
	pattern(`guide des programmes : (.+)`, "TV guide: $1"),
	pattern(`chaînes : (.+)`, "channels: $1"),
	pattern(`tendance (\S+) : (.+)`, "trending $1: $2"),
	pattern(`TMDb : HTTP (\d+)`, "TMDb: HTTP $1"),

	// Pages Films / Séries et versions d'un film
	pattern(`Films · (.+)`, "Movies · $1"),
	pattern(`Séries · (.+)`, "Series · $1"),
	pattern(`Version standard · (.+)`, "Standard version · $1"),
	pattern(`(.*)stéréo(.*)`, "$1stereo$2"),
	pattern(`(.*?)(\d+) canaux(.*)`, "$1$2 channels$3"),
	// Listes « a · b · c » (résumé du compte, libellés) : chaque partie traduite à part.
	pattern(`(.+?) · (.+)`, "$1 · $2"),
}
