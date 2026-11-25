/**
 * Application Kinoria TV (Fire TV, Android TV) : son navigateur intégré ajoute « KinoriaTV » à l'identifiant.
 * Sur TV, pas de bandes-annonces YouTube intégrées : leur vidéo s'affiche par-dessus la page (en-tête masqué) et capte
 * la télécommande.
 */
export const tvApp = /KinoriaTV/.test(navigator.userAgent);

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
