/**
 * Indique si le navigateur lit la vidéo HEVC (H.265), en 8 et en 10 bits.
 * Sinon le serveur transcode en H.264. Pour tester le transcodage depuis un navigateur qui lit le HEVC,
 * ouvrir le lecteur avec ?transcode=1.
 */
let cached: boolean | undefined;

export function browserPlaysHEVC(): boolean {
  if (typeof window !== "undefined" && new URLSearchParams(window.location.search).get("transcode") === "1") return false;
  if (cached !== undefined) return cached;
  const v = document.createElement("video");
  const ok = (type: string) => v.canPlayType(type) !== "" || (typeof MediaSource !== "undefined" && MediaSource.isTypeSupported(type));
  // Main (8 bits) et Main 10 (10 bits, films HDR).
  cached = ok('video/mp4; codecs="hvc1.1.6.L150.B0"') && ok('video/mp4; codecs="hvc1.2.4.L153.B0"');
  return cached;
}

/** Le navigateur lit-il le son Dolby (AC3, E-AC3) dans un MP4 ? Safari et Edge oui ; Chrome et Firefox non. */
export function browserPlaysDolby(): boolean {
  const v = document.createElement("video");
  return v.canPlayType('audio/mp4; codecs="ac-3"') !== "" && v.canPlayType('audio/mp4; codecs="ec-3"') !== "";
}

/** Paramètres à ajouter aux adresses de lecture : le navigateur ne lit pas le HEVC (hevc=0), ni le son Dolby (ac3=0). */
export const hevcParam = () => [browserPlaysHEVC() ? "" : "hevc=0", browserPlaysDolby() ? "" : "ac3=0"].filter(Boolean).join("&");

/**
 * Capacités annoncées au serveur pour choisir la version par défaut d'un film (?caps=4k,dv) :
 * 4k quand le navigateur lit le HEVC sur un écran d'au moins 2160 lignes, dv quand il décode le Dolby Vision.
 * Sans elles, le serveur propose au plus du 1080p sans Dolby Vision.
 */
export function capsParam(): string {
  const caps: string[] = [];
  const long = Math.max(screen.width, screen.height) * (window.devicePixelRatio || 1);
  if (browserPlaysHEVC() && long >= 3200) caps.push("4k");
  const v = document.createElement("video");
  if (v.canPlayType('video/mp4; codecs="dvh1.05.06"') !== "") caps.push("dv");
  return caps.length ? `caps=${caps.join(",")}` : "";
}
