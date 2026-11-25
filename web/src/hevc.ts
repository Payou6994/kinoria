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

/** Paramètre à ajouter aux adresses de lecture quand le navigateur ne lit pas le HEVC. */
export const hevcParam = () => (browserPlaysHEVC() ? "" : "hevc=0");
