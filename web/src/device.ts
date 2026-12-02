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

/** Application Kinoria pour iPhone et iPad : sa vue web ajoute « KinoriaiOS » à l'identifiant. */
export const iosApp = /KinoriaiOS/.test(navigator.userAgent);

/**
 * Application Kinoria pour téléphone et tablette Android (la même que Kinoria TV, en interface tactile) : sa vue web
 * ajoute « KinoriaAndroid » à l'identifiant.
 */
export const androidApp = /KinoriaAndroid/.test(navigator.userAgent);

/** Application pour téléphone ou tablette (iOS, Android) : pont « KinoriaApp ». */
const phoneApp = iosApp || androidApp;

/**
 * Pont vers le lecteur natif des applications (Media3 sur Kinoria TV et Android, VLC sur iOS) : lit le fichier
 * d'origine sans conversion. Principe : le navigateur reçoit une conversion, les applications le fichier d'origine.
 */
interface NativeBridge {
  play(json: string): void;
}

export function nativePlayer(): NativeBridge | undefined {
  const w = window as unknown as { KinoriaTV?: Partial<NativeBridge>; KinoriaApp?: Partial<NativeBridge> };
  const b = tvApp ? w.KinoriaTV : phoneApp ? w.KinoriaApp : undefined;
  return typeof b?.play === "function" ? (b as NativeBridge) : undefined;
}

/**
 * Bande-annonce dans l'application Kinoria TV : ouverte dans l'application YouTube de la TV (versions de l'application
 * qui le savent). undefined hors de l'application, ou si elle est trop ancienne.
 */
export function tvTrailer(): ((id: string) => boolean) | undefined {
  const b = (window as unknown as { KinoriaTV?: { openTrailer?: (id: string) => boolean } }).KinoriaTV;
  const open = b?.openTrailer;
  return tvApp && typeof open === "function" ? (id: string) => !!open.call(b, id) : undefined;
}

/**
 * « Changer de serveur » (menu du compte) : l'application TV, iOS ou Android revient à son écran de réglage. undefined dans un
 * navigateur (le serveur y est l'adresse de la page) ou avec une application trop ancienne.
 */
export function changeServer(): (() => void) | undefined {
  const w = window as unknown as { KinoriaTV?: { changeServer?: () => void }; KinoriaApp?: { changeServer?: () => void } };
  const b = tvApp ? w.KinoriaTV : phoneApp ? w.KinoriaApp : undefined;
  const f = b?.changeServer;
  return typeof f === "function" ? () => f.call(b) : undefined;
}

/** Application et version, lues dans l'identifiant du navigateur (« KinoriaiOS/1.0 », « KinoriaTV/1.4 »). */
export function appVersion(): string | undefined {
  const names: Record<string, string> = { iOS: "iPhone, iPad", TV: "TV", Android: "Android" };
  const m = navigator.userAgent.match(/Kinoria(iOS|TV|Android)\/([\w.]+)/);
  if (m) return `${names[m[1]]} ${m[2]}`;
  if (iosApp) return "iPhone, iPad";
  if (androidApp) return "Android";
  if (/KinoriaTV/.test(navigator.userAgent)) return "TV";
  return undefined;
}

/** Ce que le lecteur natif renvoie à la fermeture. */
export interface NativeResult {
  ended?: boolean;
  error?: string;
  position?: number;
}
