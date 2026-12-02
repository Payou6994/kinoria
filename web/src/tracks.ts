import { currentLang, t } from "./i18n";

/** Audio and subtitle tracks announced by the server (read by ffmpeg when a conversion starts). */
export interface Track {
  kind: "audio" | "subtitle";
  index: number;
  lang?: string;
  codec?: string;
  channels?: string;
  /** Profile announced by ffmpeg: "DTS-HD MA", "Dolby TrueHD + Dolby Atmos"… */
  profile?: string;
  title?: string;
  default?: boolean;
  forced?: boolean;
}

// ISO 639-2 codes (in files) to ISO 639-1 (for Intl.DisplayNames).
const iso2: Record<string, string> = {
  fre: "fr", fra: "fr", eng: "en", ger: "de", deu: "de", spa: "es", ita: "it", por: "pt", dut: "nl", nld: "nl",
  jpn: "ja", kor: "ko", chi: "zh", zho: "zh", rus: "ru", ara: "ar", tur: "tr", pol: "pl", swe: "sv", dan: "da",
  nor: "no", fin: "fi", gre: "el", ell: "el", heb: "he", hin: "hi", tha: "th", vie: "vi", ukr: "uk", ces: "cs",
  cze: "cs", hun: "hu", ron: "ro", rum: "ro",
};

// Language names in the interface language (one formatter per language).
const names = new Map<string, Intl.DisplayNames | undefined>();
function displayNames(): Intl.DisplayNames | undefined {
  const l = currentLang();
  if (!names.has(l)) {
    try {
      names.set(l, new Intl.DisplayNames([l], { type: "language" }));
    } catch {
      names.set(l, undefined);
    }
  }
  return names.get(l);
}

export function languageName(code?: string): string {
  if (!code) return t("Langue inconnue");
  const c = iso2[code] ?? code;
  const n = displayNames()?.of(c);
  return n && n !== c ? n.charAt(0).toUpperCase() + n.slice(1) : code.toUpperCase();
}

const codecs: Record<string, string> = { ac3: "Dolby Digital", eac3: "Dolby Digital Plus", truehd: "Dolby TrueHD", dts: "DTS", aac: "AAC", mp3: "MP3", opus: "Opus", flac: "FLAC" };

/** Audio name from the codec and its profile: "Dolby TrueHD Atmos", "DTS-HD MA", "DTS:X"… */
export function audioName(codec?: string, profile?: string): string {
  if (!codec) return "";
  const p = (profile ?? "").toLowerCase();
  let name = codecs[codec] ?? codec.toUpperCase();
  if (codec === "dts") {
    if (p.includes("dts:x") || p.includes("dts-x")) name = "DTS:X";
    else if (p.includes("ma")) name = "DTS-HD MA";
    else if (p.includes("hd")) name = "DTS-HD";
  }
  return p.includes("atmos") ? `${name} Atmos` : name;
}

/** High-end audio, flagged by a badge: Atmos, DTS:X, TrueHD, DTS-HD MA. */
export function premiumAudio(name?: string): boolean {
  return !!name && /Atmos|DTS:X|TrueHD|DTS-HD MA/.test(name);
}

function channels(c?: string) {
  if (!c) return "";
  if (c.startsWith("5.1")) return "5.1";
  if (c.startsWith("7.1")) return "7.1";
  if (c === "stereo") return t("stéréo");
  if (c === "mono") return "mono";
  return c;
}

/** "Français · VFF · Dolby Digital 5.1" */
export function trackLabel(t: Track): string {
  const tech = [audioName(t.codec, t.profile), channels(t.channels)].filter(Boolean).join(" ");
  const lang = languageName(t.lang);
  return [lang, trackTitle(t, lang), tech].filter(Boolean).join(" · ");
}

/** Track title without what repeats the language ("anglais [VO]" → "VO", "français" → nothing). */
function trackTitle(t: Track, lang: string): string {
  let title = (t.title ?? "").trim();
  if (title.toLowerCase().startsWith(lang.toLowerCase())) title = title.slice(lang.length);
  return title.replace(/^[\s[(·-]+|[\s\])]+$/g, "").trim();
}

const PREF = "kinoria.audioLang";

export function preferredAudioLang(): string | undefined {
  try {
    return localStorage.getItem(PREF) ?? undefined;
  } catch {
    return undefined;
  }
}

export function setPreferredAudioLang(lang?: string) {
  try {
    if (lang) localStorage.setItem(PREF, lang);
  } catch {
    /* storage unavailable: the preference is simply not remembered */
  }
}

/** Index of the audio track to pick by default: the one in the preferred language, otherwise the one the file marks as
 * default, otherwise the first (0). */
export function pickAudio(tracks: Track[]): number {
  const pref = preferredAudioLang();
  const audio = tracks.filter((t) => t.kind === "audio");
  const same = (a?: string, b?: string) => !!a && !!b && (iso2[a] ?? a) === (iso2[b] ?? b);
  return (audio.find((t) => same(t.lang, pref)) ?? audio.find((t) => t.default))?.index ?? 0;
}

// Text subtitles: the only ones the server can extract during conversion (not image subtitles).
const TEXT_SUBS = new Set(["subrip", "srt", "ass", "ssa", "mov_text", "webvtt", "text"]);

export function isTextSubtitle(t: Track): boolean {
  return t.kind === "subtitle" && TEXT_SUBS.has((t.codec ?? "").toLowerCase());
}

/** "Français · Forcés" */
export function subtitleLabel(tk: Track): string {
  const lang = languageName(tk.lang);
  const title = trackTitle(tk, lang);
  const forced = tk.forced && !/forc/i.test(title);
  return [lang, title, forced ? t("forcés") : ""].filter(Boolean).join(" · ");
}

const SUB_PREF = "kinoria.subtitleLang"; // language code, or "off"

/** Subtitle language chosen last time (ISO 639-2 code), "off", or nothing. */
export function preferredSubtitleLang(): string | undefined {
  try {
    return localStorage.getItem(SUB_PREF) ?? undefined;
  } catch {
    return undefined;
  }
}

export function setPreferredSubtitle(lang: string) {
  try {
    localStorage.setItem(SUB_PREF, lang);
  } catch {
    /* storage unavailable */
  }
}

/** Subtitle track to enable by default (-1: none): the language chosen last time, excluding
 * "forced" tracks; otherwise forced subtitles (foreign-language passages) in the language of the selected audio. */
export function pickSubtitle(tracks: Track[], audioIndex = pickAudio(tracks)): number {
  let pref: string | null = null;
  try {
    pref = localStorage.getItem(SUB_PREF);
  } catch {
    pref = null;
  }
  const sameLang = (a?: string, b?: string | null) => !!a && !!b && (iso2[a] ?? a) === (iso2[b] ?? b);
  const subs = tracks.filter(isTextSubtitle);
  if (pref && pref !== "off") {
    const chosen = subs.find((t) => sameLang(t.lang, pref) && !t.forced) ?? subs.find((t) => sameLang(t.lang, pref));
    if (chosen) return chosen.index;
  }
  const lang = tracks.find((t) => t.kind === "audio" && t.index === audioIndex)?.lang;
  const forced = subs.filter((t) => t.forced);
  return (forced.find((t) => sameLang(t.lang, lang)) ?? (lang ? undefined : forced[0]))?.index ?? -1;
}

/** Subtitle session identifier (one per converted stream). */
export function newSubtitleSession(): string {
  const b = new Uint8Array(12);
  crypto.getRandomValues(b);
  return Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
}
