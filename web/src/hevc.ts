/**
 * Tells whether the browser plays HEVC (H.265) video, in 8 and 10 bits.
 * Otherwise the server transcodes to H.264. To test transcoding from a browser that plays HEVC,
 * open the player with ?transcode=1.
 */
let cached: boolean | undefined;

export function browserPlaysHEVC(): boolean {
  if (typeof window !== "undefined" && new URLSearchParams(window.location.search).get("transcode") === "1") return false;
  if (cached !== undefined) return cached;
  const v = document.createElement("video");
  const ok = (type: string) => v.canPlayType(type) !== "" || (typeof MediaSource !== "undefined" && MediaSource.isTypeSupported(type));
  // Main (8 bits) and Main 10 (10 bits, HDR movies).
  cached = ok('video/mp4; codecs="hvc1.1.6.L150.B0"') && ok('video/mp4; codecs="hvc1.2.4.L153.B0"');
  return cached;
}

/** Does the browser play Dolby audio (AC3, E-AC3) in an MP4? Safari and Edge yes; Chrome and Firefox no. */
export function browserPlaysDolby(): boolean {
  const v = document.createElement("video");
  return v.canPlayType('audio/mp4; codecs="ac-3"') !== "" && v.canPlayType('audio/mp4; codecs="ec-3"') !== "";
}

/** Parameters to add to playback addresses: the browser doesn't play HEVC (hevc=0), nor Dolby audio (ac3=0). */
export const hevcParam = () => [browserPlaysHEVC() ? "" : "hevc=0", browserPlaysDolby() ? "" : "ac3=0"].filter(Boolean).join("&");

/**
 * Capabilities announced to the server to pick a movie's default version (?caps=4k,dv):
 * 4k when the browser plays HEVC on a screen of at least 1440 lines (2560 pixels wide), dv when it decodes Dolby Vision.
 * Without them, the server offers at most 1080p without Dolby Vision.
 */
export function capsParam(): string {
  const caps: string[] = [];
  const long = Math.max(screen.width, screen.height) * (window.devicePixelRatio || 1);
  // From 1440p screens on: a 4K picture brought down by the screen is sharper than a 1080p one (ticket #157).
  if (browserPlaysHEVC() && long >= 2500) caps.push("4k");
  const v = document.createElement("video");
  if (v.canPlayType('video/mp4; codecs="dvh1.05.06"') !== "") caps.push("dv");
  return caps.length ? `caps=${caps.join(",")}` : "";
}
