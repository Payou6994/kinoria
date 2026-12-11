/**
 * Kinoria TV application (Fire TV, Android TV): its built-in browser adds "KinoriaTV" to the user agent.
 * On TV, no embedded YouTube trailers: their video is drawn over the page (header hidden) and captures
 * the remote.
 */
export const tvApp = /KinoriaTV/.test(navigator.userAgent) || tvModeForced();

/**
 * TV mode forced in a desktop browser, to test the TV application interface without the TV:
 * ?tv=1 enables it (remembered in this browser), ?tv=0 turns it off. Use with a 960 × 540 window.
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

/** Kinoria application for iPhone and iPad: its web view adds "KinoriaiOS" to the user agent. */
export const iosApp = /KinoriaiOS/.test(navigator.userAgent);

/**
 * Kinoria application for Android phones and tablets (the same as Kinoria TV, with a touch interface): its web view
 * adds "KinoriaAndroid" to the user agent.
 */
export const androidApp = /KinoriaAndroid/.test(navigator.userAgent);

/** Phone or tablet application (iOS, Android): "KinoriaApp" bridge. */
const phoneApp = iosApp || androidApp;

/**
 * Bridge to the applications' native player (Media3 on Kinoria TV and Android, VLC on iOS): plays the original
 * file without conversion. Principle: the browser gets a conversion, the applications the original file.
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
 * Version query of the native players: the best version (best=1), except Dolby Vision profile 5 when the
 * application says its screen cannot show Dolby Vision (dv=0). Applications too old to tell keep best=1 alone.
 */
export function nativeBest(): string {
  const w = window as unknown as { KinoriaTV?: { dolbyVision?: unknown }; KinoriaApp?: { dolbyVision?: unknown } };
  const b = tvApp ? w.KinoriaTV : phoneApp ? w.KinoriaApp : undefined;
  const dv = typeof b?.dolbyVision === "function" ? (b.dolbyVision as () => unknown).call(b) : b?.dolbyVision;
  return dv === false ? "best=1&dv=0" : "best=1";
}

/**
 * Trailer in the Kinoria TV application: opened in the TV's YouTube application (application versions
 * that support it). undefined outside the application, or if it is too old.
 */
export function tvTrailer(): ((id: string) => boolean) | undefined {
  const b = (window as unknown as { KinoriaTV?: { openTrailer?: (id: string) => boolean } }).KinoriaTV;
  const open = b?.openTrailer;
  return tvApp && typeof open === "function" ? (id: string) => !!open.call(b, id) : undefined;
}

/**
 * "Change server" (account menu): the TV, iOS or Android application goes back to its setup screen. undefined in a
 * browser (the server is the page's address) or with an application that is too old.
 */
export function changeServer(): (() => void) | undefined {
  const w = window as unknown as { KinoriaTV?: { changeServer?: () => void }; KinoriaApp?: { changeServer?: () => void } };
  const b = tvApp ? w.KinoriaTV : phoneApp ? w.KinoriaApp : undefined;
  const f = b?.changeServer;
  return typeof f === "function" ? () => f.call(b) : undefined;
}

/** Application and version, read from the browser's user agent ("KinoriaiOS/1.0", "KinoriaTV/1.4"). */
export function appVersion(): string | undefined {
  const names: Record<string, string> = { iOS: "iPhone, iPad", TV: "TV", Android: "Android" };
  const m = navigator.userAgent.match(/Kinoria(iOS|TV|Android)\/([\w.]+)/);
  if (m) return `${names[m[1]]} ${m[2]}`;
  if (iosApp) return "iPhone, iPad";
  if (androidApp) return "Android";
  if (/KinoriaTV/.test(navigator.userAgent)) return "TV";
  return undefined;
}

/**
 * Native features an application may have, as the apps name them in their bridge's features: the page
 * only relies on those the app announces, so that a newer server keeps working with an older app.
 * - player: plays the original file natively; dolbyVision: answers whether its screen shows Dolby Vision;
 * - trailer: opens trailers in the TV's YouTube app; nextEpisode: « Épisode suivant » button in its player;
 * - speed: playback speed; livePanel: audio and subtitles panel on live TV;
 * - credits: « Passer le générique » and the next episode card (introStart, introEnd, creditsStart);
 * - update: installs a newer APK served by this server (installUpdate);
 * - creditsEvents: its player reports seeks and skips around the credits (eventsUrl, seriesId, episodeUuid, season).
 */
export const NATIVE_FEATURES = ["player", "dolbyVision", "trailer", "nextEpisode", "speed", "livePanel", "credits", "update", "creditsEvents"] as const;
export type NativeFeature = (typeof NATIVE_FEATURES)[number];

/** The application's version, build number and features; apps from before 1.3.0 announce nothing (empty list). */
export function nativeApp(): { version?: string; code?: number; features: Set<string> } {
  const w = window as unknown as { KinoriaTV?: { features?: () => string }; KinoriaApp?: { features?: () => string } };
  const b = tvApp ? w.KinoriaTV : phoneApp ? w.KinoriaApp : undefined;
  if (typeof b?.features !== "function") return { features: new Set() };
  try {
    const f = JSON.parse(b.features.call(b)) as { version?: string; code?: number; features?: string[] };
    return { version: f.version, code: f.code, features: new Set(f.features ?? []) };
  } catch {
    return { features: new Set() };
  }
}

/** The application has this native feature (always false in a browser and in apps from before 1.3.0). */
export const nativeHas = (feature: NativeFeature) => nativeApp().features.has(feature);

/** State of an update download, sent by the app to window.kinoriaUpdate. */
export interface UpdateState {
  progress?: number;
  installing?: boolean;
  permission?: boolean;
  error?: string;
}

/** Asks the Android app to download and install the APK at url (same server as the page). */
export function installUpdate(url: string) {
  const w = window as unknown as { KinoriaTV?: { installUpdate?: (u: string) => void }; KinoriaApp?: { installUpdate?: (u: string) => void } };
  const b = tvApp ? w.KinoriaTV : androidApp ? w.KinoriaApp : undefined;
  b?.installUpdate?.call(b, url);
}

/** What the native player returns when it closes. */
export interface NativeResult {
  ended?: boolean;
  /** Next episode requested (button, card of the end credits). */
  next?: boolean;
  error?: string;
  position?: number;
}
