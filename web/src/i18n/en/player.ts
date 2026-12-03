/** Players, live TV, guide, technical info. */
export const player: Record<string, string> = {
  // Player
  "Erreur du serveur (HTTP {status}).": "Server error (HTTP {status}).",
  "Le serveur ne répond pas.": "The server is not responding.",
  "Ce navigateur ne sait pas lire la vidéo de ce fichier (souvent du HEVC/H.265). Essayez Safari, Edge ou Chrome sous Windows.":
    "This browser can't play this file's video (often HEVC/H.265). Try Safari, Edge or Chrome on Windows.",
  "La lecture s'est interrompue.": "Playback stopped.",
  "Sous-titres": "Subtitles",
  "Image réencodée en H.264 par le GPU du serveur, mais le HDR n'a pas pu être converti : couleurs délavées. Une version H.264 ou un appareil qui lit le HEVC donnera une image juste.":
    "Picture re-encoded to H.264 by the server's GPU, but the HDR could not be converted: washed-out colours. An H.264 version or a device that plays HEVC will give an accurate picture.",
  "Image réencodée en H.264 par le GPU du serveur (ce navigateur ne lit pas le HEVC), HDR converti en SDR":
    "Picture re-encoded to H.264 by the server's GPU (this browser can't play HEVC), HDR converted to SDR",
  "Image et son d'origine recopiés sans perte ; seul le conteneur change (segments HLS)":
    "Original picture and sound copied losslessly; only the container changes (HLS segments)",
  "Image d'origine recopiée sans perte ; son multicanal converti en Dolby Digital Plus 5.1":
    "Original picture copied losslessly; multichannel sound converted to Dolby Digital Plus 5.1",
  "Image d'origine recopiée sans perte ; son multicanal converti en AAC 5.1 et le fichier remis au format MP4":
    "Original picture copied losslessly; multichannel sound converted to AAC 5.1 and the file repackaged as MP4",
  "Image d'origine recopiée sans perte ; seul le son est converti (stéréo AAC) et le fichier remis au format MP4":
    "Original picture copied losslessly; only the sound is converted (stereo AAC) and the file repackaged as MP4",
  "Fichier lu tel quel par le navigateur": "File played as is by the browser",
  "transcodage · HDR non converti": "transcoding · HDR not converted",
  "transcodage": "transcoding",
  "vidéo et son d'origine": "original video and sound",
  "vidéo d'origine · son 5.1 converti": "original video · 5.1 sound converted",
  "vidéo d'origine · son converti": "original video · sound converted",
  "lecture directe": "direct play",
  "Chargement": "Loading",
  "Lancer la lecture": "Start playback",
  "Position": "Position",
  "{current} sur {total}": "{current} of {total}",
  "Pause": "Pause",
  "Lecture": "Play",
  "Mode de lecture": "Playback",
  "Reculer de 10 secondes": "Back 10 seconds",
  "Avancer de 10 secondes": "Forward 10 seconds",
  "Activer le son": "Unmute",
  "Couper le son": "Mute",
  "Audio et sous-titres": "Audio and subtitles",
  "Audio": "Audio",
  "Désactivés": "Off",
  "image · applications seulement": "image · apps only",
  "Le navigateur n'affiche pas ces sous-titres (images). Ils s'affichent dans les applications Kinoria TV et iPhone.":
    "The browser can't display these subtitles (images). They show in the Kinoria TV and iPhone apps.",
  "Épisode suivant": "Next episode",
  "Épisode suivant : {code}": "Next episode: {code}",
  "Épisode suivant · dans {n} s": "Next episode · in {n} s",
  "Voir le générique": "Watch the credits",
  "Lire": "Play",
  "Plein écran": "Full screen",

  // Tracks
  "Langue inconnue": "Unknown language",
  "stéréo": "stereo",
  "forcés": "forced",

  // Live TV
  "Chaîne indisponible.": "Channel unavailable.",
  "Cette chaîne ne peut pas être lue ici (format de diffusion non pris en charge par ce lecteur).":
    "This channel can't be played here (broadcast format not supported by this player).",
  "Retour aux chaînes": "Back to channels",
  "EN DIRECT": "LIVE",
  "↑ ↓ chaîne précédente / suivante": "↑ ↓ previous / next channel",
  "À suivre : {title}, {time}": "Up next: {title}, {time}",
  "Favori": "Favourite",
  "Ajouter aux favoris": "Add to favourites",
  "Regarder {name}": "Watch {name}",
  "Regarder {name} (favorite)": "Watch {name} (favourite)",
  "Impossible de charger les chaînes.": "Couldn't load the channels.",
  "En direct": "Live TV",
  "Aucune chaîne : le compte ne propose pas la TV en direct, ou toutes ses catégories sont exclues dans l'administration.":
    "No channels: the account doesn't offer live TV, or all its categories are excluded in the admin settings.",
  "Affichage": "View",
  "Chaînes": "Channels",
  "Guide des programmes": "TV guide",
  "Catégories de chaînes": "Channel categories",
  "Toutes": "All",
  "Favoris": "Favourites",
  "Aucune chaîne favorite : pendant la lecture d'une chaîne, appuyez sur OK puis « Ajouter aux favoris ».":
    "No favourite channels: while watching a channel, press OK then “Add to favourites”.",

  // Programme guide
  "Plus tôt": "Earlier",
  "Maintenant": "Now",
  "Plus tard": "Later",
  "Sélectionnez une émission pour voir son résumé ; OK lance la chaîne.": "Select a programme to see its summary; OK starts the channel.",
  "Chargement du guide…": "Loading the guide…",
  "Aucune chaîne dans cette liste.": "No channels in this list.",
  "Pas de programme": "No programme information",

  // Technical information and versions
  "{n} canaux": "{n} channels",
  "Audio {n}": "Audio {n}",
  "{h} h {m}": "{h}h {m}",
  "{m} min": "{m} min",
  "Format": "Format",
  "fichier d'origine, lu par l'application": "original file, played by the app",
  "transcodage HEVC → H.264 par le serveur": "HEVC → H.264 transcoding by the server",
  "directe dans le navigateur": "direct in the browser",
  "vidéo d'origine, son converti par le serveur": "original video, sound converted by the server",
  "Vidéo": "Video",
  "Images/s": "Frame rate",
  "Débit": "Bitrate",
  "{rate} Mb/s": "{rate} Mb/s",
  "Durée": "Duration",
  "Informations techniques": "Technical details",
  "Informations techniques indisponibles pour ce film.": "Technical details unavailable for this film.",
  "Chargement…": "Loading…",
  "Le fournisseur ne déclare pas le détail vidéo et audio de ce film.": "The provider doesn't list the video and audio details for this film.",
  "Version": "Version",
  "Version :": "Version:",
  "Son : {audio}": "Audio: {audio}",
  "Débit : {rate} Mb/s": "Bitrate: {rate} Mb/s",
  "Catégorie du fournisseur : {category}": "Provider category: {category}",
  "Bande-annonce": "Trailer",
};
