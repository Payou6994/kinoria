/**
 * Application Kinoria TV (Fire TV, Android TV) : son navigateur intégré ajoute « KinoriaTV » à l'identifiant.
 * Sur TV, pas de bandes-annonces YouTube intégrées : leur vidéo s'affiche par-dessus la page (en-tête masqué) et capte
 * la télécommande.
 */
export const tvApp = /KinoriaTV/.test(navigator.userAgent);
