/**
 * Application Kinoria TV (Fire TV, Android TV) : son navigateur intégré ajoute « KinoriaTV » à l'identifiant.
 * Sur TV, pas de bandes-annonces YouTube intégrées : leur vidéo s'affiche par-dessus la page (en-tête masqué) et capte
 * la télécommande.
 */
export const tvApp = /KinoriaTV/.test(navigator.userAgent) || tvModeForced();

/**
 * Mode TV forcé dans un navigateur d'ordinateur, pour tester l'interface de l'application TV sans la TV :
 * ?tv=1 l'active (retenu dans ce navigateur), ?tv=0 le coupe. À utiliser avec une fenêtre de 960 × 540.
 */
function tvModeForced(): boolean {
  try {
    const q = new URLSearchParams(location.search).get("tv");
    if (q === "1") localStorage.setItem("kinoria.tv", "1");
    if (q === "0") localStorage.removeItem("kinoria.tv");
    return localStorage.getItem("kinoria.tv") === "1";
  } catch {
    return false;
  }
}

/** Pont vers le lecteur natif de Kinoria TV (Media3) : lit le fichier d'origine sans conversion. */
interface NativeBridge {
  play(json: string): void;
}

export function nativePlayer(): NativeBridge | undefined {
  const b = (window as unknown as { KinoriaTV?: Partial<NativeBridge> }).KinoriaTV;
  return tvApp && typeof b?.play === "function" ? (b as NativeBridge) : undefined;
}

/** Ce que le lecteur natif renvoie à la fermeture. */
export interface NativeResult {
  ended?: boolean;
  error?: string;
  position?: number;
}
